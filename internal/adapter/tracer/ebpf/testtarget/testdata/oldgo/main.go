// Command oldgo は、古い Go でビルドしたバイナリの読み取りを確かめる小さなプログラム。Go 1.8 でもビルドできる書き方だけを使う。
// 標準入力の1行ごとに sync を1回呼ぶ。
package main

import (
	"bufio"
	"fmt"
	"os"
)

type meta struct {
	UID string
}

// pod の meta は、Go 1.8 以前のデバッグ情報では名前が main.meta になり、Hook の型は、Go 1.9 以前では大きさがない。
type pod struct {
	meta
	Name     string
	Replicas int
	Hook     func(string) error
}

//go:noinline
func sync(key string, p *pod, obj interface{}) (total int, err error) {
	doubled := p.Replicas * 2
	total = doubled + len(key)
	fmt.Println(key, obj, total) // probe:oldgo
	return total, nil
}

// unnamed と blank は、名前のない戻り値と、名前が _ の戻り値を持つ。どちらも、入口では引数として見せない。
//
//go:noinline
func unnamed(n int) (int, error) { return n, nil }

//go:noinline
func blank(n int) (_ int, _ error) { return n, nil }

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		_, _ = unnamed(1)
		_, _ = blank(1)
		_, _ = sync(sc.Text(), &pod{meta: meta{UID: "u-1"}, Name: "web", Replicas: 3}, &pod{meta: meta{UID: "u-2"}, Name: "obj", Replicas: 5})
	}
}
