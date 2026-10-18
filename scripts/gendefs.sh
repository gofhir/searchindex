#!/usr/bin/env bash
# Regenera los datos embebidos de definitions/ desde los packages oficiales del
# núcleo FHIR (descargados y verificados por scripts/fetch-packages.sh).
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
cd "$here"
scripts/fetch-packages.sh >/dev/null
for v in r4 r4b r5; do
  core=$(ls .cache/packages/hl7.fhir."$v".core-*.tgz)
  go run ./cmd/gendefs -package "$core" -out "definitions/data/$v.json.gz"
done
