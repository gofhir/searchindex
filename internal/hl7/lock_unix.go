// Copiado de go-fhir-mutator internal/hl7/lock_unix.go (commit f39eafa); los comentarios en inglés
// son los del origen (plan 001c §3.1).

//go:build unix

package hl7

import (
	"os"
	"syscall"
)

func lock(f *os.File) error       { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX) }
func lockShared(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_SH) }
func unlock(f *os.File) error     { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
