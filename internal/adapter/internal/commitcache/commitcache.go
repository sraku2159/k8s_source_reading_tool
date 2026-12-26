// Package commitcache は、コミットから読み取った結果を、コミットのハッシュごとに覚えておく。同じハッシュのファイルの中身は
// 変わらないので、覚えた結果は古くならない。アダプターの中だけで使う（internal）。
package commitcache

import "sync"

// size は、覚えておくコミットの数。
const size = 8

// Cache は、コミットのハッシュから、読み取った結果へ。ゼロ値で使える。複数の goroutine から使ってよい。
type Cache[V any] struct {
	mu     sync.Mutex
	values map[string]V
	order  []string // 覚えた順。いっぱいになったら、先頭のものから忘れる
}

// Load は、commit について覚えた値を返す。なければ read で読み取って覚える。read のエラーは覚えずに返す。read を待つあいだは
// ロックを持たないので、同時に呼ぶと read が重なることがあり、そのときは先に覚えた値を返す。値は共有するので書き換えない。
func (c *Cache[V]) Load(commit string, read func() (V, error)) (V, error) {
	if v, ok := c.get(commit); ok {
		return v, nil
	}
	v, err := read()
	if err != nil {
		var zero V
		return zero, err
	}
	return c.add(commit, v), nil
}

func (c *Cache[V]) get(commit string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.values[commit]
	return v, ok
}

// add は v を覚えて返す。すでに覚えた値があれば、それを返す。
func (c *Cache[V]) add(commit string, v V) V {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.values[commit]; ok {
		return old
	}
	if len(c.order) >= size {
		delete(c.values, c.order[0])
		c.order = c.order[1:]
	}
	if c.values == nil {
		c.values = map[string]V{}
	}
	c.values[commit] = v
	c.order = append(c.order, commit)
	return v
}
