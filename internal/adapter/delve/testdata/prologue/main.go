// Command prologue は、関数の名前で置くブレークポイントの番地と、eBPF の入口の uprobe の番地を比べるテスト
// （probeentry_test.go）でビルドするだけのプログラム。動かさない。sync はスタックの確かめとフレームを持つ、
// Kubernetes の controller の sync に似た形の関数。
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

func main() {
	c := &controller{}
	_ = c.sync(context.Background(), os.Args[0])
}
