package searchindex_test

import (
	"encoding/json"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/gofhir/searchindex"
	"github.com/gofhir/searchindex/ucum"
)

// TestBenchConstruct mide la construcción en frío (plan 005, §3.2): cargar las
// definiciones y New. definitions.R4() y las otras usan sync.Once, así que
// repetirlas en un proceso mide la reutilización: cada medición es un proceso
// nuevo, lanzado por make bench (scripts/bench.sh) con
// SEARCHINDEX_BENCH_CONSTRUCT=<R4|R4B|R5|none>. «none» no construye nada y da
// la base: el RSS y el heap del proceso con los modelos ya cargados (se
// crean al iniciar el paquete de test, antes de medir). Escribe una línea
// JSON; sin la variable se omite.
func TestBenchConstruct(t *testing.T) {
	which := os.Getenv("SEARCHINDEX_BENCH_CONSTRUCT")
	if which == "" {
		t.Skip("SEARCHINDEX_BENCH_CONSTRUCT not set (make bench)")
	}
	out := struct {
		Version        string  `json:"version"`
		LoadMS         float64 `json:"loadMs"`
		NewMS          float64 `json:"newMs"`
		HeapBaseBytes  uint64  `json:"heapBaseBytes"`
		HeapDefsBytes  uint64  `json:"heapDefsBytes"`
		HeapTotalBytes uint64  `json:"heapTotalBytes"`
		MaxRSSBytes    uint64  `json:"maxRssBytes"`
	}{Version: which}
	out.HeapBaseBytes = heapAfterGC()
	if which != "none" {
		var v version
		for _, c := range versions {
			if c.name == which {
				v = c
			}
		}
		if v.name == "" {
			t.Fatalf("unknown version %q", which)
		}
		start := time.Now()
		defs, err := v.defs()
		if err != nil {
			t.Fatal(err)
		}
		out.LoadMS = float64(time.Since(start).Microseconds()) / 1000
		out.HeapDefsBytes = heapAfterGC()
		canon, err := ucum.New()
		if err != nil {
			t.Fatal(err)
		}
		start = time.Now()
		e, err := searchindex.New(searchindex.Config{Definitions: defs, Model: benchModel(v), Quantities: canon})
		if err != nil {
			t.Fatal(err)
		}
		out.NewMS = float64(time.Since(start).Microseconds()) / 1000
		out.HeapTotalBytes = heapAfterGC()
		runtime.KeepAlive(e)
		runtime.KeepAlive(defs)
	}
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Fatal(err)
	}
	out.MaxRSSBytes = uint64(ru.Maxrss)
	if runtime.GOOS != "darwin" {
		out.MaxRSSBytes *= 1024 // Linux lo da en KB; macOS, en bytes
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("BENCHCONSTRUCT %s", raw)
}

// heapAfterGC es el heap vivo después de un GC.
func heapAfterGC() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}
