#!/usr/bin/env bash
# Una ronda de benchmarks (plan 005, §3.2), la que comparten scripts/bench.sh y
# scripts/bench_do.py. Se corre desde la raíz del código que se mide.
# Uso: bench_round.sh <work> <benchtime>, con bench.test y query.test ya
# compilados en <work> y SEARCHINDEX_PACKAGES definido. Agrega a los .txt de <work>.
set -euo pipefail
work=$1
benchtime=$2
case $(uname) in
  Darwin) timeflag=-l rss_re='maximum resident set size' ;;
  *) timeflag=-v rss_re='Maximum resident set size' ;;
esac

# timed <salida> <comando...>: corre el comando, guarda su stdout y agrega una
# línea «RSS <bytes>» con el máximo del proceso.
timed() {
  local out=$1 tlog
  shift
  tlog=$(mktemp "$work/time.XXXXXX")
  /usr/bin/time $timeflag "$@" >>"$out" 2>"$tlog" || { cat "$tlog" >&2; tail -n 20 "$out" >&2; exit 1; }
  local rss
  rss=$(grep "$rss_re" "$tlog" | grep -Eo '[0-9]+' | head -1)
  if [[ $(uname) == Darwin ]]; then echo "RSS ${rss:-0}" >>"$out"; else echo "RSS $((${rss:-0} * 1024))" >>"$out"; fi
}

for v in none R4 R4B R5; do
  SEARCHINDEX_BENCH_CONSTRUCT=$v timed "$work/construct-$v.txt" "$work/bench.test" -test.run '^TestBenchConstruct$' -test.v
done
for v in R4 R4B R5; do
  timed "$work/extract-$v.txt" "$work/bench.test" -test.run '^$' -test.bench "^(BenchmarkExtract|BenchmarkExtractBySize|BenchmarkExtractParallel)\$/^$v\$" -test.benchtime "$benchtime"
  echo "ROUND" >>"$work/extract-$v.txt"
  timed "$work/parse-$v.txt" "$work/query.test" -test.run '^$' -test.bench "^BenchmarkParse\$/^$v\$" -test.benchtime "$benchtime"
  timed "$work/match-$v.txt" "$work/query.test" -test.run '^$' -test.bench "^BenchmarkMatch\$/^$v\$" -test.benchtime "$benchtime"
done
