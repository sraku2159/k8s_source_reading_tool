// Command prologue は、関数の名前で置くブレークポイントのアドレスと、eBPF の入口の uprobe のアドレスを比べるテスト
// （probeentry_test.go）でビルドするだけのプログラム。動かさない。sync はスタックの確かめとフレームを持つ、
// Kubernetes の controller の sync に似た形の関数。far はフレームが大きい関数。
package main

import (
	"context"
	"fmt"
	"os"
)

type controller struct{ base int }

//go:noinline
func (c *controller) sync(ctx context.Context, key string) error {
	var counts [64]int
	for i := range counts {
		counts[i] = len(key) + i + c.base
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, key, counts[3])
	return nil
}

// far の引数 n は、-N -l のビルドでは、大きい buf の向こう側に置かれる。arm64 では、n を読む位置が1命令に収まらず、中断のあとに
// 先頭からやり直す命令の列になる（binfo.OnceAddr）。
//
//go:noinline
func far(n int) int {
	var buf [6000]int
	next := n + 1 // far:line
	return next + buf[n%len(buf)]
}

func main() {
	c := &controller{}
	_ = c.sync(context.Background(), os.Args[0])
	_ = far(len(os.Args))
}
