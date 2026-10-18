.PHONY: check fmt vet test ci

check: fmt vet test

# Lo que corre CI (.github/workflows/ci.yml): check más las validaciones sobre
# los packages oficiales. La diferencial contra server (check-server-diff)
# necesita la copia local de go-fhir-server y no corre en CI.
ci: check check-packages

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...

test:
	go test ./...

# Descarga los packages oficiales (checksums fijados) y verifica que los datos
# embebidos son idénticos a cargarlos en tiempo de ejecución.
.PHONY: check-packages gendefs
check-packages:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -run TestEmbeddedMatchesPackages -v ./definitions/
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -run 'TestOfficialExamples' -v .

# Regenera los archivos dorados (testdata/golden) desde los ejemplos oficiales.
# Revisar siempre el diff antes de aceptarlo.
.PHONY: golden
golden:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages SEARCHINDEX_UPDATE_GOLDEN=1 go test -count=1 -run 'TestOfficialExamples$$' .

# Regenera definitions/data desde los packages oficiales.
gendefs:
	scripts/gendefs.sh

# Prueba diferencial contra el Extractor de gofhir/server (necesita la copia
# local de go-fhir-server; no la modifica).
.PHONY: check-server-diff
check-server-diff:
	scripts/server-diff.sh
