// テスト用の小さいプログラム。sites_test.go が linux/arm64 向けに -N -l でビルドして解析する。
package main

import (
	"fmt"
	"os"
)

func root(n int) int {
	x := first(n)
	y := second(n)
	fmt.Println(x, y)
	return x + y
}

func first(n int) int {
	if n > 10 {
		return third(n)
	}
	return n * 2
}

func second(n int) int { return n + 1 }

func third(n int) int { return n - 1 }

func main() { os.Exit(root(len(os.Args)) & 0) }
