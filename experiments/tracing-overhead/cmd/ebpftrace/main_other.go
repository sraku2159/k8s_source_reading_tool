//go:build !linux

// ebpftrace は案C（自作の eBPF）の試作。uprobe と BPF を使うので Linux でだけ動く。
package main

import "log"

func main() { log.Fatal("ebpftrace runs only on Linux") }
