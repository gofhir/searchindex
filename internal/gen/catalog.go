package gen

// ADR-003 (docs/adr/003-catalogo-del-generador.md): los valores que el
// generador pone en cada tipo de dato y los elementos que no genera. La
// especificación da la forma de cada tipo en prosa (datatypes.html) y en las
// StructureDefinition; los valores concretos son una decisión del generador.
// Es el único archivo de gen con nombres de tipos o elementos FHIR.

import (
	"crypto/sha1" //nolint:gosec // G505: Attachment.hash es SHA-1 por especificación (ADR-007)
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
)

const (
	// defaultMaxDepth: hay rutas de SearchParameter de R5 a profundidad 4
	// (DeviceDefinition.classification.type.coding.display; plan 001b H7).
	defaultMaxDepth = 4
	// hardDepth acota la recursión por elementos obligatorios (mutator: 6).
	hardDepth = 6
	// maxListItems: ítems de una lista en la variante de listas, uno por
	// código del binding o por tipo de destino (plan 001b H6).
	maxListItems = 20

	// placeholderSystem: un OID que IANA reserva para documentación, que
	// ningún code system usa. HL7 rechaza example.org en Coding.system e
	// Identifier.system (tomado de go-fhir-mutator, seed.PlaceholderSystem).
	placeholderSystem = "urn:oid:1.3.6.1.4.1.32473.1"
	// placeholderURL: HL7 rechaza example.org en los url y no intenta
	// descargar de localhost (mutator, placeholderURL).
	placeholderURL = "http://localhost/fhir/gen"
)

// systemFor: un system de relleno único por ruta (plan 001b H2): una rama del
// OID de documentación por ubicación.
func systemFor(loc string) string { return placeholderSystem + "." + pathNumber(loc) }

// Cardinalidades de ElementDefinition.max.
const (
	maxZero      = "0"
	maxOne       = "1"
	maxUnbounded = "*"
)

// Valores del metamodelo (StructureDefinition, CodeSystem) que lee el generador.
const (
	kindResource         = "resource"
	kindPrimitive        = "primitive-type"
	derivationSpecial    = "specialization"
	derivationConstraint = "constraint"
	contentComplete      = "complete"
	resourceStructure    = "StructureDefinition"
	resourceValueSet     = "ValueSet"
	resourceCodeSystem   = "CodeSystem"
)

// bindingRequired: la fuerza de binding que obliga a tomar un código del
// ValueSet (terminologies.html, ElementDefinition.binding.strength). C9 del
// plan 001d deja fuera de las variantes sanas los opcionales sin código.
const bindingRequired = "required"

// La estructura de un package FHIR (.tgz) y de sus referencias canónicas.
const (
	packageDir      = "package"
	packageManifest = "package.json"
	jsonSuffix      = ".json"
	versionSep      = "#" // «nombre#versión», como lo nombra validator_cli
	canonicalSep    = "|" // «url|versión» (references.html, canonical)
	versionAny      = "*" // include.version: todas las versiones (valueset.html §4.9.5)
	errNoManifest   = "no package/package.json"
)

// Propiedades de concepto que excluyen un código de la expansión (CodeSystem
// notSelectable/abstract, status retired/deprecated), como profile.selectable
// del mutator.
var (
	unselectableFlags  = map[string]bool{"notSelectable": true, "abstract": true}
	unselectableStatus = map[string]bool{"retired": true, "deprecated": true}
)

const propertyStatus = "status"

// Elementos y claves JSON que el generador escribe.
const (
	keyResourceType = "resourceType"
	keyID           = "id"
	keyContained    = "contained"
	keyReference    = "reference"
	keyIdentifier   = "identifier"
	keyType         = "type"
	keySystem       = "system"
	keyValue        = "value"
	keyCode         = "code"
	keyDisplay      = "display"
	keyVersion      = "version"
	keyUse          = "use"
	keyText         = "text"
	keyCoding       = "coding"
	keyConcept      = "concept"
)

// Primitivos con reglas propias en el generador.
const (
	typeString    = "string"
	typeURI       = "uri"
	typeCode      = "code"
	typeID        = "id"
	typeCanonical = "canonical"
	typeBoolean   = "boolean"
)

// Formas alternativas de referencia de la variante de formas
// (references.html §2.3.0.2, §2.3.0.8; bundle.html §3.3.1.4.2).
const (
	historySuffix  = "/_history/1"
	urnUUIDPrefix  = "urn:uuid:"
	urnUUIDSuffix  = "-0000-4000-8000-000000000001"
	containedIDPfx = "gen-c"

	// Clases de borde de la variante _edges (plan 001b-2 M1).
	EdgeIdentifierTypeTextOnly  = "identifier-type-text-only"
	EdgeIdentifierEmptyTypeCode = "identifier-empty-type-coding"
	EdgeCodingSystemOnly        = "coding-system-only"
	EdgeCodingNoCode            = "coding-system-display-no-code"
	EdgeCodingVersionOnly       = "coding-version-only"
	EdgeConceptNoText           = "codeableconcept-empty-coding-no-text"
	EdgeContactPointNoValue     = "contactpoint-no-value"
	EdgeReferenceAll            = "reference-literal-identifier-type"
	EdgeReferenceURNType        = "reference-urn-type"
	versionSuffix               = "-v" // Coding.version de relleno
)

// Tipos que el generador trata de forma especial.
const (
	typeReference         = "Reference"
	typeCodeableReference = "CodeableReference"
	typeCoding            = "Coding"
	typeCodeableConcept   = "CodeableConcept"
	typeIdentifier        = "Identifier"
	typeContactPoint      = "ContactPoint"
	typeBackbone          = "BackboneElement"
	typeElement           = "Element"
	typeResource          = "Resource"
	systemTypePrefix      = "http://hl7.org/fhirpath/System."
	fhirTypeExtension     = "http://hl7.org/fhir/StructureDefinition/structuredefinition-fhir-type"
)

// skippedEverywhere no se generan en ningún nivel: las extensiones tienen
// reglas propias (sus StructureDefinition de contexto), fuera del 001b.
var skippedEverywhere = map[string]bool{"extension": true, "modifierExtension": true}

// skippedOnResource no se generan en la raíz del recurso: la narrativa (xhtml)
// y los recursos contenidos, que necesitarían una instancia propia.
var skippedOnResource = map[string]bool{"text": true, "contained": true}

// skippedTypes no se generan: los recursos embebidos (Bundle.entry.resource,
// Parameters.parameter.resource), que son otra instancia.
var skippedTypes = map[string]bool{typeResource: true}

// pathHash es un identificador corto y estable de una ubicación: hace único
// cada valor generado (plan 001b H2).
func pathHash(loc string) string {
	h := fnv.New32a()
	h.Write([]byte(loc))
	return fmt.Sprintf("%08x", h.Sum32())
}

// pathNumber es pathHash como número decimal, para los valores numéricos de
// texto (teléfonos, OID).
func pathNumber(loc string) string {
	h := fnv.New32a()
	h.Write([]byte(loc))
	return fmt.Sprintf("%d", h.Sum32())
}

// primitive devuelve el valor de un primitivo en una ubicación y si el tipo se
// genera. Los de texto llevan el hash de la ubicación (únicos por ruta) y los
// strings un acento, para ejercitar la normalización. Cada valor cumple la
// regex del tipo en su StructureDefinition (TestPrimitiveValuesMatchRegex).
func primitive(typ, loc string) (any, bool) {
	h := pathHash(loc)
	switch typ {
	case typeString, "markdown":
		return "gen " + h + " Núñez", true
	case typeCode:
		return "gen-" + h, true
	case typeID:
		return "gen-" + h, true
	case typeURI:
		return placeholderURL + "/" + h, true
	case "url":
		return placeholderURL + "/" + h, true
	case typeCanonical:
		return placeholderURL + "/StructureDefinition/gen-" + h + "|1.0", true
	case "oid":
		return "urn:oid:2.25." + pathNumber(loc), true
	case "uuid":
		return "urn:uuid:" + h + "-0000-4000-8000-000000000000", true
	case typeBoolean:
		return true, true
	case "integer", "positiveInt", "unsignedInt":
		return 1, true
	case "integer64":
		return "1", true // R5: integer64 se escribe como string JSON
	case "decimal":
		return 1.5, true
	case "date":
		return "2020-01-15", true
	case "dateTime":
		return "2020-01-15T10:30:00Z", true
	case "instant":
		return "2020-01-15T10:30:00.000Z", true
	case "time":
		return "10:30:00", true
	case "base64Binary":
		return "aGVsbG8=", true
	case "xhtml":
		// Narrative.div: un div de XHTML con su namespace y texto
		// (narrative.html; plan 001d C10).
		return `<div xmlns="http://www.w3.org/1999/xhtml">gen ` + h + `</div>`, true
	}
	return nil, false
}

// isPrimitive: el tipo es un primitivo según su StructureDefinition
// (kind = primitive-type), no por cómo se escribe su nombre.
func (g *Generator) isPrimitive(typ string) bool {
	sd, ok := g.sds[typ]
	return ok && sd.Kind == kindPrimitive
}

// reference arma una referencia relativa a un tipo de recurso, única por ruta.
func reference(target, loc string) map[string]any {
	return map[string]any{keyReference: target + "/gen-" + pathHash(loc)}
}

// canonicalTo arma un canonical a un recurso de un tipo, único por ruta.
func canonicalTo(target, loc string) string {
	return placeholderURL + "/" + target + "/gen-" + pathHash(loc) + "|1.0"
}

// typeOfProfile: el tipo que define una StructureDefinition, por su URL; si no
// está en el package, el último segmento de la URL.
func (g *Generator) typeOfProfile(url string) string {
	if sd, ok := g.sds[url]; ok {
		return sd.Type
	}
	return url[strings.LastIndex(url, "/")+1:]
}

// ADR-007 (plan 001d-2, R3): Attachment.size y Attachment.hash se derivan de
// Attachment.data. La regla está en prosa, no en una invariante (R4
// datatypes.html#Attachment): size es «the number of bytes of data that make
// up this attachment (before base64 encoding, if that is done)» y hash «the
// calculated hash of the data using SHA-1. Represented using base64».
const (
	typeAttachment = "Attachment"
	keyData        = "data"
	keySize        = "size"
	keyHash        = "hash"
)

// attachmentDigest: los bytes de data decodificado y su SHA-1 en base64;
// false si data no es base64.
func attachmentDigest(data string) (int, string, bool) {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return 0, "", false
	}
	sum := sha1.Sum(raw) //nolint:gosec // G401: ver el import
	return len(raw), base64.StdEncoding.EncodeToString(sum[:]), true
}

// deriveAttachment reescribe size y hash del Attachment construido en loc
// desde su data, y sus hojas desde start (las que escribió ese Attachment);
// sin data los quita. size conserva su forma JSON
// (número en R4 y R4B, string en R5, donde es integer64).
func (b *builder) deriveAttachment(loc string, obj map[string]any, start int) {
	// Sin data no hay nada que medir: "" también es base64 válido (hallazgo
	// de Codex, ronda 1).
	data, hasData := obj[keyData].(string)
	size, hash, ok := 0, "", false
	if hasData {
		size, hash, ok = attachmentDigest(data)
	}
	if !ok {
		delete(obj, keySize)
		delete(obj, keyHash)
	}
	if s, present := obj[keySize]; ok && present {
		if _, isText := s.(string); isText {
			obj[keySize] = strconv.Itoa(size)
		} else {
			obj[keySize] = size
		}
	}
	if _, present := obj[keyHash]; ok && present {
		obj[keyHash] = hash
	}
	kept := b.nodes[:start]
	for _, n := range b.nodes[start:] {
		switch n.Location {
		case loc + "." + keySize:
			if !ok {
				continue
			}
			n.Value = strconv.Itoa(size)
		case loc + "." + keyHash:
			if !ok {
				continue
			}
			n.Value = hash
		}
		kept = append(kept, n)
	}
	b.nodes = kept
}
