# ADR-003 — Catálogo de valores del generador de recursos de prueba

**Estado:** Propuesto. Pasa a Aceptado cuando CI corra su verificación.
**Fecha:** 18-10-2026 · **Plan:** `docs/plans/001b-generador-de-recursos.md` §3.2

## Contexto

`internal/gen` genera recursos de prueba desde las `StructureDefinition`. La estructura (elementos, cardinalidades, tipos, `binding`, `targetProfile`) sale del package (regla 5). Los **valores** concretos no están en ninguna definición. La especificación da la forma de cada tipo en prosa (`datatypes.html`), y para los primitivos, una expresión regular en la `StructureDefinition` del tipo.

## Decisión

`internal/gen/catalog.go` es el único archivo de `gen` con nombres FHIR. Incluye los tipos y elementos que escribe y los valores del metamodelo que lee: `kind`, `derivation`, cardinalidades y propiedades de los `CodeSystem`. Si un tipo es primitivo se decide con `kind = primitive-type` del package, no por cómo se escribe su nombre. Contiene:
- **Una tabla de valores por primitivo,** con el hash de la ubicación en los de texto, para que cada valor sea único por ruta. Los `string` llevan un acento, para ejercitar la normalización de la ADR-001 de `searchindex`.
- **Los valores de relleno que acepta el validador de HL7,** tomados de `go-fhir-mutator` (commit `f39eafa`):
  - un OID de documentación de IANA para `Coding.system` e `Identifier.system`;
  - `http://localhost/fhir/gen` para las `url` y, desde el 001d (C2), también para los `canonical`. El validador rechaza `example.org` en todo canonical; con `-no-http-access`, uno en localhost deja solo una advertencia (plan 001d, hecho 1);
  - `Coding.version` solo en los codings con system de relleno (001d, C3): en un system real, una versión inventada es un error. La mutación E9 del 001b la usa para ver que la versión no se indexa.
- **La fuerza de binding `required`** (001d, C9): un elemento opcional con binding `required` a un ValueSet que no da ningún código no se escribe en las variantes sanas. Va en la variante `_unsourced`, que conserva la cobertura de esas rutas.
- **`Resource.id`** con la gramática de `id` en las tres versiones: ADR-005.
- **La expansión de los binding:** ADR-006.
- **Lo que no se genera:** las extensiones, la narrativa de la raíz (`Resource.text`) y los recursos embebidos. Desde el 001d (C10), una `Narrative` fuera de la raíz lleva su `div` obligatorio: un `div` de XHTML con su namespace, de la tabla de primitivos. Un objeto que el corte de profundidad dejaría vacío o solo con `id` no se escribe (`ele-1`).
- **Parámetros:**
  - profundidad 4 para los elementos opcionales y 6 para los obligatorios;
  - hasta 20 ítems por lista, uno por código del *binding* o por tipo de destino;
  - para los `Reference(Resource)`, los tipos que da el consumidor (*hints*).

Las referencias, los `CodeableReference` y los códigos se construyen en `build.go` desde los `targetProfile` y los `binding` del package.

## Verificación

- `TestPrimitiveValuesMatchRegex` (`internal/gen`): cada valor de la tabla cumple la regex de su tipo, en R4, R4B y R5.
- `TestNodesResolve` (`internal/gen`): cada nodo registrado existe en el recurso, con su valor.
- `TestFHIRNamesOnlyInCatalog` (`internal/gen`): `build.go` y `gen.go` no tienen literales con nombres FHIR.
- `TestTextValuesUniquePerPath` y `TestDeterministic` (`internal/gen`): valores de texto únicos por ruta, salvo los de un conjunto cerrado; e instancias y nodos idénticos entre corridas, en las tres versiones.
- `TestBindingNodesComeFromTheirValueSet` y `TestInstancesHaveAllVariants` (`internal/gen`): cada valor marcado como de un conjunto cerrado está en la expansión de su `ValueSet`, o es un tipo de recurso; cada tipo tiene sus variantes base, de listas y de formas.
- `TestGeneratedResources`: procedencia por campo, completitud, referencias y alcance sobre las instancias generadas.
- `TestCanonicalsUseThePlaceholderBase`, `TestCodingVersionOnlyOnFillers` (`internal/gen/values_test.go`) y los tests de `internal/gen/unsourced_test.go` (001d).
- `make check-packages`.
