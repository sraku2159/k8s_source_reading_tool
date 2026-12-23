//go:build linux

package forksnap_test

import "golang.org/x/sys/unix"

func pcOf(r *unix.PtraceRegs) uint64 { return r.Rip }
func arg0(r *unix.PtraceRegs) uint64 { return r.Rax }

// setCloneFlags は、clone を呼ぶ直前のレジスタの、flags を書き換える。
func setCloneFlags(r *unix.PtraceRegs, flags uint64) { r.Rdi = flags }

// breakLen は int3 で上書きするバイト数。
const breakLen = 1
