#!/usr/bin/env bash
# Regenera los datos embebidos de definitions/ desde los locks de fhirpkg
# (definitions/locks/*.lock, solo el núcleo de cada versión) y los packages
# oficiales (descargados y verificados por scripts/fetch-packages.sh).
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
cd "$here"
scripts/fetch-packages.sh >/dev/null
for v in r4 r4b r5; do
  go run ./cmd/gendefs -lock "definitions/locks/$v.lock" -dir .cache/packages -out "definitions/data/$v.json.gz"
done
