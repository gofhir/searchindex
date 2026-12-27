#!/usr/bin/env bash
# Benchmarks de searchindex (plan 005, §3.2): extracción por versión, por
# tamaño de recurso y en paralelo, y construcción en frío. Escribe
# docs/evidence/<fecha>-bench.md con la mediana y el rango de varias rondas.
# Informativo, sin umbrales.
#
# Cada medición corre en un proceso nuevo, con el binario de test compilado una
# vez: la construcción (cargar las definiciones y New) en un proceso por
# versión y ronda, porque definitions.R4() usa sync.Once; la extracción en otro
# proceso por versión y ronda, para que su RSS no incluya la carga. El RSS es
# el máximo del proceso entero (/usr/bin/time), junto a lo que ese proceso hizo.
#
# BENCH_ROUNDS (por defecto 5) y BENCH_TIME (por defecto 1s) ajustan la corrida.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
cd "$here"
scripts/fetch-packages.sh >/dev/null
export SEARCHINDEX_PACKAGES=$here/.cache/packages
rounds=${BENCH_ROUNDS:-5}
benchtime=${BENCH_TIME:-1s}
work=$(mktemp -d "${TMPDIR:-/tmp}/searchindex-bench.XXXXXX")
trap 'rm -rf "$work"' EXIT

go test -c -o "$work/bench.test" .
# El parser de consultas (plan 010, criterio 9): su propio binario.
go test -c -o "$work/query.test" ./query

for _ in $(seq "$rounds"); do
  scripts/bench_round.sh "$work" "$benchtime"
done

stamp=$(date +%Y-%m-%d-%H%M)
out=docs/evidence/$stamp-bench.md
mkdir -p docs/evidence
python3 -I scripts/bench_report.py "$work" "$out" "$rounds" "$benchtime" \
  "$(git rev-parse --short HEAD)" "$(git status --porcelain | wc -l | tr -d ' ')" \
  "$(go env GOVERSION)" \
  "$(go list -m -f '{{.Path}} {{.Version}}' github.com/gofhir/fhirpath github.com/gofhir/models/r4/v2 github.com/gofhir/models/r4b/v2 github.com/gofhir/models/r5/v2 | tr '\n' ';')"
echo "$out"
