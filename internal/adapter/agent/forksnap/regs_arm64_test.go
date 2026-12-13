//go:build linux

package forksnap_test

import "golang.org/x/sys/unix"

func pcOf(r *unix.PtraceRegs) uint64 { return r.Pc }
func arg0(r *unix.PtraceRegs) uint64 { return r.Regs[0] }

// breakLen は BRK #0 で上書きするバイト数。
const breakLen = 4
