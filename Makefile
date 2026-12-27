.PHONY: check fmt vet test ci

check: fmt vet test

# Lo que corre CI (.github/workflows/ci.yml): check más las validaciones sobre
# los packages oficiales y los veredictos de HL7 versionados.
ci: check check-packages check-hl7

fmt:
	@out=$$(gofmt -l .); if [ -n "$$out" ]; then echo "gofmt:"; echo "$$out"; exit 1; fi

vet:
	go vet ./...
	go vet -tags hl7 ./...

test:
	go test ./...
	# El canonicalizador se comparte entre Extract concurrentes (plan 003).
	go test -race -run TestCanonicalizerIsConcurrent ./ucum
	# Un Extractor compartido entre goroutines, sin packages (plan 005).
	go test -race -run TestExtractIsConcurrent .

# Descarga los packages oficiales (checksums fijados) y verifica que los datos
# embebidos son idénticos a cargarlos en tiempo de ejecución. Corre todos los
# tests de la raíz con los packages, no una lista: un test que los necesita no
# puede quedar sin correr (plan 002a, ronda 1 del review).
.PHONY: check-packages gendefs
check-packages:
	scripts/fetch-packages.sh
	scripts/fetch-packages.sh $(CURDIR)/scripts/hl7-packages.sha256 >/dev/null
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -v ./definitions/
	# La raíz tarda unos 250-300 s en local y el runner de CI es ~2,2 veces más
	# lento: el timeout por defecto (10m) no alcanza; 20m deja ~2x de margen.
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -timeout 20m -v .
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -v ./internal/gen/

# Veredictos de HL7 de los generados (plan 001c). check-hl7 no necesita
# Java: verifica testdata/hl7 contra la población y el ambiente fijados. hl7
# los actualiza con validator_cli (Java; unos 40 minutos desde cero, después
# incremental por contenido) y poda lo que ya no se genera.
.PHONY: check-hl7 hl7
check-hl7:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -count=1 -v ./internal/hl7/ ./internal/verdict/
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -tags hl7 -count=1 -run 'TestHL7Verdicts|TestNoProfileOrAttachmentErrors|TestHL7DateForms' -v .

# HL7_TIMEOUT: desde cero, con 2 JVM, el 001d midió unos 3,3 s por recurso
# (5.312 recursos: cerca de 5 h). HL7_WORKERS: JVM simultáneas, de 1 a 2.
HL7_TIMEOUT ?= 8h
HL7_WORKERS ?= 2

hl7:
	scripts/fetch-packages.sh
	scripts/fetch-hl7.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages SEARCHINDEX_HL7_UPDATE=1 SEARCHINDEX_HL7_WORKERS=$(HL7_WORKERS) go test -tags hl7 -count=1 -timeout $(HL7_TIMEOUT) -run 'TestHL7Verdicts|TestHL7DateForms' -v .

# C8 del plan 001d: las causas que quedan en testdata/hl7, las transiciones
# respecto de la corrida base y la proyección. Sin Java; necesita la caché de
# .cache/hl7 y la historia de git.
.PHONY: hl7-causes
hl7-causes:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages go test -tags hl7 -count=1 -run 'TestHL7Causes|TestForbiddenRulesJudgeLocations' -v .

# Regenera los archivos dorados (testdata/golden) desde los ejemplos oficiales.
# Revisar siempre el diff antes de aceptarlo.
.PHONY: golden
golden:
	scripts/fetch-packages.sh
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages SEARCHINDEX_UPDATE_GOLDEN=1 go test -count=1 -run 'TestOfficialExamples$$|TestGeneratedResources' .
	SEARCHINDEX_PACKAGES=$(CURDIR)/.cache/packages SEARCHINDEX_UPDATE_GOLDEN=1 go test -count=1 -run 'TestUnresolvedBindingsGolden' ./internal/gen

# Regenera definitions/data desde los packages oficiales.
gendefs:
	scripts/gendefs.sh

# Benchmarks (plan 005, §3.2): extracción por versión, por tamaño y en
# paralelo, y construcción en frío, en procesos nuevos. Escribe
# docs/evidence/<fecha>-bench.md. Informativo. BENCH_ROUNDS y BENCH_TIME.
.PHONY: bench
bench:
	scripts/bench.sh

# Los benchmarks de BASE contra HEAD_REF en un droplet temporal de DigitalOcean,
# que se destruye siempre (scripts/bench_do.py). Crea recursos que se pagan:
# exige CONFIRM_CREATE=yes. Sus pruebas, sin red: scripts/bench_do_test.py.
.PHONY: bench-do
BASE ?= 7ff9a1b
HEAD_REF ?= HEAD
bench-do:
	CONFIRM_CREATE=$(CONFIRM_CREATE) python3 -I scripts/bench_do.py run --base $(BASE) --head $(HEAD_REF)

# Reporte de evidencia fechado (carta §3, «Estado generado»): commit, comandos y
# su salida resumida, en docs/evidence/. El registro de cada incremento enlaza
# el reporte; no copia cifras a mano.
.PHONY: evidence
evidence:
	scripts/evidence.sh

# Mutaciones de los oráculos (carta §10): inyecta defectos en copias del repo y
# exige que un oráculo los detecte sin los dorados. Escribe su reporte en
# docs/evidence/. Con 3 workers (MUTATION_WORKERS), unos 30 minutos desde
# cero. Reutiliza las detecciones cuya clave no cambió (.cache/mutations.json);
# MUTATION_FRESH=1 las ignora (cierre de un incremento). Medido el 20-10-2026,
# 18 mutaciones: 367 s con 3 workers y 329 s con 6.
.PHONY: mutations
mutations:
	scripts/fetch-packages.sh >/dev/null
	python3 -I scripts/mutations.py
