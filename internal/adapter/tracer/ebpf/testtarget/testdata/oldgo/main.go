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
	doubled := p.Replicas * 2 // probe:declare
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

// retry の宣言は2行にまたがり、戻り値 err と同じ名前の変数を中でも宣言する。中の関数リテラルは、n と err を外から受け取り、同じ名前の
// 変数も宣言する。
//
//go:noinline
func retry(key string,
	n int) (err error) {
	attempt := func() error {
		err = check(n)
		fmt.Println(key, n, err) // probe:captured
		if n := n + 1; n > 1 {
			err := check(n)
			fmt.Println(err)
		}
		return err
	}
	if err := check(n); err != nil {
		return err
	}
	return attempt()
}

//go:noinline
func check(n int) error {
	if n < 0 {
		return fmt.Errorf("negative: %d", n)
	}
	return nil
}

// answer は、同じ名前で型の違う変数 reply を、中のブロックと外側で宣言する（etcd 3.2 の (*EtcdServer).Txn と同じ形。#980）。
//
//go:noinline
func answer(p *pod, cached bool) (*pod, error) {
	if cached {
		var reply *pod
		reply = p
		return reply, nil
	}
	reply, err := wrap(p)
	if err != nil {
		return nil, err
	}
	return reply.(*pod), nil // probe:shadowed
}

//go:noinline
func wrap(p *pod) (interface{}, error) { return p, nil }

// atMost は、入口のスタックの確かめがなく、比較の分岐がある（#945）。Go 1.8 の arm64 は、ほかの関数を呼ばない関数にも確かめを
// 入れるので、go:nosplit で外す。
//
//go:nosplit
//go:noinline
func atMost(n, limit uint) uint {
	if n <= limit {
		return n
	}
	return limit
}

// bigFrame と hugeFrame は、フレームが大きく、入口のスタックの確かめの形がふつうの関数と違う。hugeFrame は 64KiB を超える。
//
//go:noinline
func bigFrame(n uint) byte {
	var a [8000]byte
	a[n] = 1
	return *address(&a[n])
}

//go:noinline
func hugeFrame(n uint) byte {
	var a [100000]byte
	a[n] = 1
	return *address(&a[n])
}

//go:noinline
func address(p *byte) *byte { return p }

func main() {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		_ = bigFrame(atMost(1, 2)) + hugeFrame(1)
		_, _ = unnamed(1)
		_, _ = blank(1)
		_ = retry("retry", 1)
		_, _ = answer(&pod{}, false)
		_, _ = sync(sc.Text(), &pod{meta: meta{UID: "u-1"}, Name: "web", Replicas: 3}, &pod{meta: meta{UID: "u-2"}, Name: "obj", Replicas: 5})
	}
}
