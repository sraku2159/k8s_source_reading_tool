// Package derived は、定義の一覧から作った値を持ち、一覧が変わったら作り直す。動かしたまま読み直した定義を、次に使うときから
// 効かせるのに使う。アダプターの中だけで使う（internal）。
package derived

import (
	"slices"
	"sync"
)

// Value は、いまの定義の一覧 []D から作った値 V。複数の goroutine から使ってよい。
type Value[D, V any] struct {
	current func() []D
	equal   func(a, b D) bool
	build   func([]D) (V, error)

	mu    sync.Mutex
	from  []D // value を作った一覧
	value V
}

// New は、current の返す一覧から build で作る Value を返す。最初の値をここで作り、作れなければそのエラーを返す。equal は、
// 2つの定義が同じかを返す。current と build は、渡された一覧を書き換えない。
func New[D, V any](current func() []D, equal func(a, b D) bool, build func([]D) (V, error)) (*Value[D, V], error) {
	from := current()
	value, err := build(from)
	if err != nil {
		return nil, err
	}
	return &Value[D, V]{current: current, equal: equal, build: build, from: from, value: value}, nil
}

// Get は、いまの一覧から作った値を返す。一覧が前と同じなら、前に作った値をそのまま返す。作り直せなければエラーを返し、
// 前の値は残す。
func (v *Value[D, V]) Get() (V, error) {
	from := v.current()
	v.mu.Lock()
	defer v.mu.Unlock()
	if slices.EqualFunc(from, v.from, v.equal) {
		return v.value, nil
	}
	value, err := v.build(from)
	if err != nil {
		var zero V
		return zero, err
	}
	v.from, v.value = from, value
	return value, nil
}
