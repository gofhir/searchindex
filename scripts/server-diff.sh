#!/usr/bin/env bash
# Prueba diferencial contra el Extractor de gofhir/server (plan 001 §4).
#
# Crea un worktree temporal y sin rama de go-fhir-server (SERVER_REPO, por
# defecto ../go-fhir-server) en su HEAD, copia tools/serverdump como
# cmd/indexdump, lo corre con las dependencias de server sobre los ejemplos
# oficiales y escribe .cache/server-diff/{r4,r4b,r5}.ndjson. Después borra el
# worktree: server no se modifica. Finalmente corre la comparación.
set -euo pipefail
here=$(cd "$(dirname "$0")/.." && pwd)
server=${SERVER_REPO:-$here/../go-fhir-server}
out=$here/.cache/server-diff
tmp=$(mktemp -d)
wt=$tmp/server
"$here/scripts/fetch-packages.sh" >/dev/null
git -C "$server" worktree add --detach "$wt" HEAD >/dev/null
trap 'git -C "$server" worktree remove --force "$wt"; rm -rf "$tmp"' EXIT
mkdir -p "$wt/cmd/indexdump" "$out"
grep -v '^//go:build ignore$' "$here/tools/serverdump/main.go" > "$wt/cmd/indexdump/main.go"
commit=$(git -C "$server" rev-parse HEAD)
echo "server $commit"
for v in r4 r4b r5; do
  pkg=$(ls "$here"/.cache/packages/hl7.fhir.$v.examples-*.tgz)
  # Los logs de server (slog) van a un archivo; un error de go run se ve.
  (cd "$wt" && go run ./cmd/indexdump -version $v -package "$pkg" -out "$out/$v.ndjson" 2>"$out/$v.log") ||
    { cat "$out/$v.log"; exit 1; }
  echo "$v: $(wc -l < "$out/$v.ndjson") resources"
done
echo "$commit" > "$out/server-commit"
cd "$here"
SEARCHINDEX_PACKAGES=$here/.cache/packages SEARCHINDEX_SERVER_DIFF=$out SEARCHINDEX_SERVER_COMMIT=$commit \
  go test -count=1 -run TestDiffAgainstServerExtractor -v .
