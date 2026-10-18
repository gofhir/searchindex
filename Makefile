.PHONY: check fmt vet test ci

check: fmt vet test

# Lo que corre CI (.github/workflows/ci.yml): check más las validaciones sobre
# los packages oficiales y los veredictos de HL7 versionados. La diferencial contra server (check-server-diff)
# necesita la copia local de go-fhir-server y no corre en CI.
ci: check check-packages check-hl7

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...
	go vet -tags hl7 ./...

test:
	go test ./...

# Descarga los packages oficiales (checksums fijados) y verifica que los datos
# embebidos son idénticos a cargarlos en tiempo de ejecución.
.PHONY: check-packages gendefs
check-packages:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -run TestEmbeddedMatchesPackages -v ./definitions/
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -run 'TestOfficialExamples|TestGenerated' -v .
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -v ./internal/gen/

# Veredictos de HL7 de los generados (plan 001c). check-hl7 no necesita
# Java: verifica testdata/hl7 contra la población y el ambiente fijados. hl7
# los actualiza con validator_cli (Java; unos 40 minutos desde cero, después
# incremental por contenido) y poda lo que ya no se genera.
.PHONY: check-hl7 hl7
check-hl7:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -v ./internal/hl7/ ./internal/verdict/
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -tags hl7 -count=1 -run TestHL7Verdicts -v .

hl7:
	scripts/fetch-packages.sh
	scripts/fetch-hl7.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages SEARCHINDEX_HL7_UPDATE=1 go test -tags hl7 -count=1 -timeout 4h -run TestHL7Verdicts -v .

# Regenera los archivos dorados (testdata/golden) desde los ejemplos oficiales.
# Revisar siempre el diff antes de aceptarlo.
.PHONY: golden
golden:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages SEARCHINDEX_UPDATE_GOLDEN=1 go test -count=1 -run 'TestOfficialExamples$$|TestGeneratedResources' .

# Regenera definitions/data desde los packages oficiales.
gendefs:
	scripts/gendefs.sh

# Prueba diferencial contra el Extractor de gofhir/server (necesita la copia
# local de go-fhir-server; no la modifica).
.PHONY: check-server-diff
check-server-diff:
	scripts/server-diff.sh

# Reporte de evidencia fechado (carta §3, «Estado generado»): commit, comandos y
# su salida resumida, en docs/evidence/. El registro de cada incremento enlaza
# el reporte; no copia cifras a mano.
.PHONY: evidence
evidence:
	scripts/evidence.sh

# Mutaciones de los oráculos (carta §10): inyecta defectos en copias del repo y
# exige que un oráculo los detecte sin los dorados. Escribe su reporte en
# docs/evidence/. Tarda unos 15 minutos.
.PHONY: mutations
mutations:
	scripts/fetch-packages.sh >/dev/null
	python3 -I scripts/mutations.py
