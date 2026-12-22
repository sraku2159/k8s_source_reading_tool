// Command target は、起動してすぐ終了コード 3 で終わる、実験 0029 の試験用のプログラム。
package main

import (
	"fmt"
	"os"
)

var loaded = load("config")

//go:noinline
func load(name string) string { return name + ".yaml" }

func init() { setup("init") }

//go:noinline
func setup(name string) { fmt.Fprintln(os.Stderr, "setup", name) }

//go:noinline
func step(n int) int { return n + 1 }

func main() {
	step(1)
	step(2)
	fmt.Fprintln(os.Stderr, "fatal:", loaded)
	os.Exit(3)
}
