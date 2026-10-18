// Copiado de go-fhir-mutator internal/hl7/lock_other.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

//go:build !unix

package hl7

import "os"

// Without flock, concurrent runs sharing a cache file may interleave lines; OpenCache skips the
// lines that do not parse.
func lock(*os.File) error       { return nil }
func lockShared(*os.File) error { return nil }
func unlock(*os.File) error     { return nil }
