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
  - `http://localhost/fhir/gen` para las `url`;
  - `example.org` solo para los `canonical`.
- **Lo que no se genera:** las extensiones, la narrativa (`xhtml`), los recursos contenidos y embebidos.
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
- `make check-packages`.
