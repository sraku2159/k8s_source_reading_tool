//go:build linux

package forksnap_test

import "golang.org/x/sys/unix"

func pcOf(r *unix.PtraceRegs) uint64 { return r.Pc }
func arg0(r *unix.PtraceRegs) uint64 { return r.Regs[0] }
