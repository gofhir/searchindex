// Package searchindex calcula los valores de búsqueda de cada SearchParameter
// a partir de un recurso FHIR en JSON, con la semántica FHIR resuelta: tokens,
// textos normalizados, fechas como intervalos según su precisión, referencias
// normalizadas, cantidades con su forma canónica UCUM y composites
// correlacionados.
//
// La librería no sabe nada de almacenamiento: no calcula hashes ni conoce
// tablas. Cada motor decide cómo guardar los valores.
//
// La versión de FHIR (R4, R4B, R5) y los SearchParameter de las guías de
// implementación entran por la interfaz Definitions y el modelo FHIRPath de
// gofhir/models. Diseño en docs/DESIGN.md.
package searchindex
