// Command oldgo は、古い Go でビルドしたバイナリの読み取りを確かめる小さなプログラム。Go 1.15 でもビルドできる書き方だけを使う。
// 標準入力の1行ごとに sync を1回呼ぶ。
package main

import (
	"bufio"
	"fmt"
	"os"
)

type pod struct {
	Name     string
	Replicas int
}

//go:noinline
func sync(key string, p *pod, obj interface{}) (total int, err error) {
	doubled := p.Replicas * 2
	total = doubled + len(key)
	fmt.Println(key, obj, total) // probe:oldgo
	return total, nil
}

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		_, _ = sync(sc.Text(), &pod{Name: "web", Replicas: 3}, &pod{Name: "obj", Replicas: 5})
	}
}
