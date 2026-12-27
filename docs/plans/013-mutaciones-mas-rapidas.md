# 013 — Mutaciones más rápidas (propuesta)

**Estado:** plan v2 (27-12-2026), tras la ronda adversarial 1 (§6), **aprobado por el usuario (27-12-2026)**. No se implementa antes de cerrar el 012. Solo toca `scripts/mutations.py`; producción y tests no cambian.

## 1. Problema

`make mutations` juzga 850 mutaciones de a una. La corrida completa del 26-12-2026 tardó 2 h 32 min con 1 worker ([2010](../evidence/2026-12-26-2010-mutations.md)). La del 27-12-2026, con la máquina cargada por otras sesiones, llevaba 370 en unos 90 minutos y se cortó.

## 2. Medición

Seis mutaciones de áreas distintas, en una copia aparte, con la caché de compilación caliente y la máquina cargada (carga ~30 en 12 núcleos). Segundos; «directo» es la propuesta de D1:

| Id | Copia | `go vet` | Unitarios | Oráculo | Total hoy | Directo + copia | Primero |
|---|---|---|---|---|---|---|---|
| HI2 (`query`) | 0,7 | 1,1 | 14,4 | 4,7 | 20,9 | 2,5 | hoy |
| RV5 (`query`) | 0,3 | 1,9 | 14,9 | 5,2 | 22,3 | 2,5 | hoy |
| E1 (raíz) | 0,4 | 1,8 | 19,8 | 6,1 | 28,1 | 4,8 | directo |
| AF11 (`definitions`) | 0,7 | 1,8 | 19,4 | 7,8 | 29,7 | 4,1 | directo |
| G1 (`internal/gen`) | 0,9 | 2,0 | 10,8 | 22,1 | 35,8 | 24,5 | directo |
| Q5 (`internal/hl7`) | 0,4 | 1,3 | 1,6 | 7,0 | 10,3 | 2,6 | directo |

- Los dos modos dieron el mismo veredicto en las seis.
- El segundo modo de cada fila aprovecha lo que compiló el primero. En HI2 y RV5 eso favorece a «directo»; en las otras cuatro, a «hoy».
- **El mayor costo son los tests unitarios** (55 % del total de la muestra), que solo llenan la columna «Unit tests failing» y no deciden nada.
- La muestra es chica: sirve para elegir el cambio, no para prometer un total.

## 3. Diseño (v2)

**D1. Los tests unitarios salen del camino normal.** No deciden el veredicto y son el mayor costo. La columna dice «not run»; `MUTATION_UNIT=1` los corre, también para una fila reutilizada que no los tenga.

**D2. `go vet` se queda, y primero.** Cuesta entre 1 y 2 s, y así «no compila» conserva su precedencia de hoy: una mutación que rompe cualquier paquete nunca cuenta como detectada (hallazgo 1).

**D3. Después, las pistas solo en los paquetes que las definen**, entre los autorizados (`oracle_pkgs`) y con el nombre exacto y el tag `hl7`. Se prueba la primera pista; si pasa, las demás; si ninguna falla, falta o el nombre no se encuentra, corren todos los oráculos en todos los paquetes que pueden verla, como hoy. Las cinco mutaciones con pista de `-race` (A1 a A5) van directo a `race_run`, como hoy.

**D4. Un proceso que aborta no es «sin detectar».** Hoy `oracle_run` descarta el código de salida: si Go muere sin `--- FAIL`, da el mismo resultado que un test que pasa. Pasa a informar «infrastructure error», como ya hace `race_run`. No escondía nada (la corrida igual terminaba en error), pero daba el motivo equivocado.

**D5. La caché.** Sube `CACHE_VERSION`. Un destino que no es Go se rechaza con un error claro: hoy no hay ninguno y su clave se calculaba mal. Las 74 mutaciones de `adr_check_test.go` suman a su clave lo que lee esa comprobación (`docs/adr` y el `Makefile`).

**Fuera de alcance:** acotar la clave de la caché al paquete del oráculo (774 de las 850 se detectan en paquetes cuyos tests compilan `query`, así que ayudaría poco), más workers (con 3, el sistema mató una corrida por memoria), partir los tests de la raíz y correr en una máquina remota.

## 4. Riesgos

- **Se pierde el recuento de unitarios** como dato de diagnóstico, salvo que se pida.
- **Una pista vieja** solo cuesta tiempo: se cae al camino completo.
- **La meta de tiempo no está probada:** la muestra es de seis y con la máquina cargada.

## 5. Criterio de salida

1. Las 850 detectadas, comparadas id por id con la unión de los reportes [2010](../evidence/2026-12-26-2010-mutations.md) (844) y [1140](../evidence/2026-12-27-1140-mutations.md) (que incluye las seis restantes).
2. Casos de prueba del script: no aplica, no compila en otro paquete aunque el oráculo falle, ningún oráculo la ve, pista equivocada, pista con nombre repetido (`TestNear`), un `_test.go` con tag `hl7` (D32), carrera (A1) y proceso abortado.
3. Los dos jueces, el de hoy y el nuevo, sobre una muestra de unas 20 mutaciones de todas las áreas, con el mismo código, cada uno con su propia caché de compilación: mismo veredicto y tiempo de cada uno.
4. Tiempo de una corrida completa sin caché, con 1 worker, incluida la línea base y con la carga anotada. Meta: menos de 1 hora, contra 2 h 32 min.
5. `make check` en verde y la fila de `make mutations` de `CLAUDE.md` al día.

## 6. Ronda adversarial 1 (Codex, 27-12-2026)

| # | Hallazgo | Resolución |
|---|---|---|
| 1 (alto) | Sin `go vet` antes, una mutación que rompe otro paquete saldría «detectada» | Aceptado: D2 |
| 2 (alto) | Un proceso abortado se confunde con «sin detectar» | Aceptado: D4. Es de antes de este plan y no escondía fallas, solo daba mal el motivo |
| 3 (alto) | La clave de un destino que no es Go sale mal, y no incluye lo que lee la comprobación de los ADR | Aceptado: D5. Comprobado; hoy ningún destino del catálogo es de ese tipo |
| 4 (medio) | Pistas repetidas en otro paquete, viejas o con varios nombres | Aceptado: D3 |
| 5 (medio) | A1 necesita `-race` | Aceptado: D3 lo dice de forma explícita |
| 6 (medio) | Una fila reutilizada seguiría sin el recuento al pedirlo | Aceptado: D1 |
| 7 (medio) | Referencia de 844 contra 850, y mediciones sesgadas | Aceptado en parte: criterios 1 y 3. No se repite una corrida completa con el juez de hoy: costaría horas y la unión de los dos reportes ya cubre los 850 |
