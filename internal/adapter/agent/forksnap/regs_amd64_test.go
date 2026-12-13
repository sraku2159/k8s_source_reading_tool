//go:build linux

package forksnap_test

import "golang.org/x/sys/unix"

func pcOf(r *unix.PtraceRegs) uint64 { return r.Rip }
func arg0(r *unix.PtraceRegs) uint64 { return r.Rax }
