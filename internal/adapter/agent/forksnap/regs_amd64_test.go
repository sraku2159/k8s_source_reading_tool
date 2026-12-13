//go:build linux

package forksnap_test

import "golang.org/x/sys/unix"

func pcOf(r *unix.PtraceRegs) uint64 { return r.Rip }
func arg0(r *unix.PtraceRegs) uint64 { return r.Rax }

// breakLen は int3 で上書きするバイト数。
const breakLen = 1
