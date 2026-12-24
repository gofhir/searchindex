# gofhir/searchindex

Librería Go que calcula los valores de búsqueda de cada `SearchParameter` desde un recurso FHIR en JSON. No sabe nada de almacenamiento: devuelve un índice en memoria (tokens, strings, URI, referencias, fechas, números, cantidades, composites y `near`) y quien la use decide cómo guardarlo.

Todo sale de la especificación: los parámetros, la herencia y los tipos se leen de los packages oficiales de FHIR; el código de producción no nombra recursos ni elementos (salvo las excepciones de las ADR).

## Estado

- Tajada 0 de la carta del núcleo cerrada: los nueve tipos de parámetro de búsqueda están implementados. El plan 005 cerró con el benchmark y la revisión de adopción.
- Versiones FHIR: R4 (4.0.1), R4B (4.3.0) y R5 (5.0.0), con definiciones embebidas. Los tests cubren las tres.
- Pendientes conocidos (recurso contenido en otro recurso, `:text` de R5 sobre `display`): [`docs/plans/README.md`](docs/plans/README.md).
- El repo aún no tiene remoto: hasta que CI corra en verde, las ADR siguen «Propuestas».

## Instalación

```sh
go get github.com/gofhir/searchindex
```

Necesita Go 1.26 o superior. Dependencias directas: `gofhir/fhirpath`, `gofhir/models`, `gofhir/ucum` y `shopspring/decimal`.

## Uso

Este código es [`example_test.go`](example_test.go); `make check` lo ejecuta y verifica su salida, así que no se desactualiza.

```go
import (
	"fmt"
	"log"
	"time"

	r4 "github.com/gofhir/models/r4/v2"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/definitions"
	"github.com/gofhir/searchindex/ucum"
)

func ExampleExtractor_Extract() {
	defs, err := definitions.R4()
	if err != nil {
		log.Fatal(err)
	}
	canon, err := ucum.New()
	if err != nil {
		log.Fatal(err)
	}
	x, err := searchindex.New(searchindex.Config{
		Definitions: defs,
		Model:       r4.FHIRPathModel(),
		Quantities:  canon,
	})
	if err != nil {
		log.Fatal(err)
	}

	observation := []byte(`{
		"resourceType": "Observation",
		"id": "obs-1",
		"status": "final",
		"code": {"coding": [{"system": "http://loinc.org", "code": "2160-0"}]},
		"subject": {"reference": "Patient/123"},
		"effectiveDateTime": "2026-03-10",
		"valueQuantity": {"value": 5, "unit": "mg", "system": "http://unitsofmeasure.org", "code": "mg"}
	}`)

	// La zona del tenant: las fechas sin zona horaria se leen en ella.
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		log.Fatal(err)
	}
	res, err := x.Extract("Observation", observation, loc)
	if err != nil {
		log.Fatal(err)
	}

	code := res.Index.Tokens["code"][0]
	fmt.Println("code:", code.System, code.Code)
	subject := res.Index.References["subject"][0]
	fmt.Println("subject:", subject.Kind, subject.Type, subject.ID)
	date := res.Index.Dates["date"][0]
	fmt.Println("date:", date.Start.Format(time.RFC3339), date.End.Format(time.RFC3339))
	q := res.Index.Quantities["value-quantity"][0]
	fmt.Println("value-quantity:", q.Canonical.Value, q.Canonical.Code)
	// Una fecha sin hora no lleva zona (datatypes.html#dateTime): su día se lee
	// en la zona del tenant. Un dato con problemas dejaría aquí su advertencia.
	for _, w := range res.Warnings {
		fmt.Println("warning:", w.Param, w.Reason)
	}
	// Output:
	// code: http://loinc.org 2160-0
	// subject: relative Patient 123
	// date: 2026-03-10T03:00:00Z 2026-03-11T03:00:00Z
	// value-quantity: 0.005 g
}
```

`Result.Index` agrupa los valores por código del parámetro (`Tokens`, `Strings`, `URIs`, `References`, `Dates`, `Numbers`, `Quantities`, `Composites`, `Coordinates`). Los tipos están en [`index.go`](index.go).

### El intervalo de un valor de fecha

`DateValue.Range(loc)` da el intervalo `[Start, End)` de un valor de fecha ya descompuesto, con la misma aritmética de la [ADR-008](docs/adr/008-fechas.md) que usa `Extract` (la hora local que no existe, la que se repite, el día que no existe). La gramática del texto de una consulta no está aquí: es de quien la interpreta. Los errores se distinguen con `errors.Is`: `ErrInvalidDateValue`, `ErrNoLocalTime`, `ErrNoLocalDay` y `ErrZoneData` (la base de zonas, no la entrada: responder con un error del servidor). Este código es `ExampleDateValue_Range` en [`example_test.go`](example_test.go).

```go
santiago, _ := time.LoadLocation("America/Santiago")
day := searchindex.DateValue{Year: 2026, Month: 9, Day: 6, Precision: searchindex.PrecisionDay}
r, err := day.Range(santiago) // [2026-09-06T04:00:00Z, 2026-09-07T03:00:00Z): dura 23 horas

midnight := searchindex.DateValue{Year: 2026, Month: 9, Day: 6, Minute: 30, Precision: searchindex.PrecisionMinute}
_, err = midnight.Range(santiago) // errors.Is(err, searchindex.ErrNoLocalTime)
```

`Hour` y `Minute` son capacidad aritmética, no formas FHIR válidas (la búsqueda exige los minutos si hay hora): rechazarlas es de quien valida la gramática.

## Contrato de `Extract(resourceType, resource, loc)`

- **Sin I/O.** `resolve()` de FHIRPath no lee el almacenamiento: arma `{"resourceType", "id"}` desde el texto de la referencia, lo justo para que `where(resolve() is Patient)` filtre por tipo. Puede correr dentro de una transacción.
- **Concurrente.** Un `Extractor` se comparte entre goroutines (`TestExtractIsConcurrent`, con `-race`). Las expresiones compiladas quedan en una caché LRU (`Config.CacheSize`).
- **Zona del tenant.** `loc` es la zona en que se leen las fechas sin zona horaria. Con `nil` se usa UTC: quien la olvide indexa los días en UTC.
- **Error, advertencia o `Unsupported`.** `Extract` solo falla si el JSON no es un objeto o si `resourceType` no coincide. Los problemas del dato van a `Result.Warnings`; los de la definición (parámetro o tipo de valor que no se sabe indexar), a `Extractor.Unsupported()`, una vez por par. Nada se descarta en silencio.
- **`VersionedModel`.** `Config.Model` es obligatorio, tiene que implementar `fhirpath.ElementOrder` y, si implementa `fhirpath.VersionedModel`, ser de la misma versión que las definiciones; `New` lo rechaza si no.
- **Recursos contenidos (plan 011a, [ADR-012](docs/adr/012-busqueda-entre-recursos.md)).** `Result.Contained` trae, por id local, cada recurso de `contained` indexado con los parámetros de su propio tipo (`ContainedResource{Type, Index, Warnings}`), y `Result.ContainedIndexed` es verdadero cuando `Extract` los indexó. Los contenidos no están en `Result.Index`: no son resultados de búsqueda. **Cambia el contrato de escritura:** quien guarda el `Result` tiene que guardar los dos campos, y sobre un `Result` guardado antes (sin ellos) una cadena que sigue `#id` es `ErrIndeterminate`, nunca un `false`.
- **`Quantities` es opcional.** Sin canonicalizador, `Quantity.Canonical` queda en `nil`. El subpaquete [`ucum`](ucum/) da uno exacto sobre `gofhir/ucum`.

## Cargar packages en tiempo de ejecución

Además de `definitions.R4()`, `R4B()` y `R5()`, `definitions.FromContext(c)` arma las definiciones desde un [`fhirpkg.Context`](https://github.com/gofhir/fhirpkg) (v0.3.0): el núcleo y las guías de implementación de un lock, con la precedencia de `fhirpkg` (ADR-003 de `fhirpkg`). Este repo no decide nada: traduce.

**Cambio incompatible (plan 009).** `definitions.LoadPackages`, `LoadPackagesWith`, `Options`, `Selection`, `Set.Overrides()` y `Set.Selections()` ya no existen. Los packages se abren con `fhirpkg.Open(lock, dir)` y la selección se da al construir el `Context`.

```go
lock, _ := fhirpkg.ReadLockFile("r4-us-core.lock")
pkgs, _ := fhirpkg.Open(lock, "packages")
c, _ := fhirpkg.NewContext(pkgs, fhirpkg.WithSelection([]fhirpkg.Selection{
	{Type: "Observation", URL: "http://hl7.org/fhir/us/core/SearchParameter/us-core-observation-patient"},
}))
set, err := definitions.FromContext(c)
```

Una guía puede traer un `SearchParameter` con otra URL pero el mismo `code` que uno del núcleo para el mismo tipo. `Set.Conflicts()` los lista, con su ganador y el paso que decidió: `selected` (la selección del llamador), `not-experimental`, `closest-base` (el tipo más cercano en la cadena `baseDefinition`), `core-first` (a igual nivel, el del núcleo) o `unresolved`. Un código `unresolved` no se indexa: sale de `SearchParameters(tipo)` y va a `Extractor.Unsupported()` con el motivo «conflicting SearchParameter definitions», sin hacer fallar la carga. Los diagnósticos de la selección están en `Context.Selections()`. Los perdedores siguen en `AllSearchParameters` y `SearchParameterByURL`.

`Set.Fingerprint()` es la huella del contenido: quien guarda un índice la registra para detectar un catálogo distinto al leerlo. **Límite:** `FromContext` falla si el catálogo efectivo trae dos versiones, o dos definiciones, de una misma URL, porque aquí una definición se identifica por su URL. Los packages oficiales se descargan con `make check-packages`, con su SHA-256 fijado en `scripts/packages.sha256`; los locks de R4, R4B y R5 están en `definitions/locks/`.

## Qué no hace

- Hashes, combos ni el formato de almacenamiento ([DESIGN](docs/DESIGN.md) §9, decisión 4).
- Parsear consultas ni comparar valores: eso es del buscador que consuma el índice.
- Leer recursos referenciados: no hace I/O. Las cadenas, `_has` y compartimentos de `query.Match` reciben los otros recursos por la interfaz `query.Resources` ([ADR-012](docs/adr/012-busqueda-entre-recursos.md)).

## Referencias de corrección

La referencia es la especificación núcleo: los oráculos de `source_*_test.go` (cada regla cita su sección), los ejemplos oficiales de HL7 en R4, R4B y R5, el dorado por versión y el veredicto del validador oficial de HL7 sobre los recursos generados. No se compara con `server`.

## Comandos

`make check` (el que hay que correr antes de dar algo por terminado), `make check-packages`, `make check-hl7`, `make mutations` y los demás están en la tabla de [`CLAUDE.md`](CLAUDE.md#comandos). El costo de construcción y extracción por versión: [`docs/evidence/2026-11-01-1527-bench.md`](docs/evidence/2026-11-01-1527-bench.md).

## Documentación

- [`docs/DESIGN.md`](docs/DESIGN.md): requisitos, entradas, salida y diferencias deliberadas.
- [`docs/adr/`](docs/adr/): decisiones (tipos por tipo de parámetro, gramática de referencias, fechas, catálogo del generador, divergencias del validador...).
- [`docs/plans/`](docs/plans/): un plan por incremento, con su registro; [`README.md`](docs/plans/README.md) es el punto de reanudación.
- [`docs/revision/2026-11-01-adopcion.md`](docs/revision/2026-11-01-adopcion.md): lo que el núcleo necesita saber para adoptar la librería.
