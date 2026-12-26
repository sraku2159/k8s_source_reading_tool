package forksnap

import (
	"reflect"
	"testing"
)

// 上限を置き換えても作った数は続けて数え、上限を上げると差の分だけ取れる。数えても元の quota は変わらない。
func TestQuota(t *testing.T) {
	var q quota
	if !q.exhausted("f") {
		t.Error("a function with no limit is not exhausted")
	}
	q = q.withLimits(map[string]int{"f": 2, "g": 1})
	before := q
	q = q.counted("f")
	if before.made["f"] != 0 {
		t.Errorf("counted changed the original quota: made = %v", before.made)
	}
	if q.exhausted("f") {
		t.Error("f is exhausted after 1 of 2")
	}
	q = q.counted("f")
	if !q.exhausted("f") || q.exhausted("g") {
		t.Errorf("after 2 of f: exhausted(f) = %v, exhausted(g) = %v", q.exhausted("f"), q.exhausted("g"))
	}
	addrs := map[uint64]string{0x10: "f", 0x20: "g", 0x30: "f"}
	if got, want := q.armable(addrs), map[uint64]string{0x20: "g"}; !reflect.DeepEqual(got, want) {
		t.Errorf("armable = %v, want %v", got, want)
	}
	q = q.withLimits(map[string]int{"f": 3})
	if q.exhausted("f") || q.made["f"] != 2 {
		t.Errorf("after raising f to 3: exhausted = %v, made = %d, want false, 2", q.exhausted("f"), q.made["f"])
	}
	if !q.exhausted("g") {
		t.Error("g is still armable after it left the limits")
	}
	q = q.withLimits(map[string]int{"f": 1})
	if !q.exhausted("f") {
		t.Error("f is armable after lowering its limit below the count")
	}
}

// 置いている int3 と欲しい int3 から、外すアドレス、置くアドレス、名前だけ変えるアドレスを出す。
func TestDiffBreakpoints(t *testing.T) {
	for _, c := range []struct {
		name         string
		placed, want map[uint64]string
		remove, add  []uint64
		rename       map[uint64]string
	}{
		{name: "empty", rename: map[uint64]string{}},
		{name: "first", want: map[uint64]string{0x30: "f", 0x10: "g"}, add: []uint64{0x10, 0x30}, rename: map[uint64]string{}},
		{name: "same", placed: map[uint64]string{0x10: "f"}, want: map[uint64]string{0x10: "f"}, rename: map[uint64]string{}},
		{name: "remove all", placed: map[uint64]string{0x20: "f", 0x10: "f"}, remove: []uint64{0x10, 0x20}, rename: map[uint64]string{}},
		{
			name:   "mixed",
			placed: map[uint64]string{0x10: "f", 0x20: "g", 0x30: "h"},
			want:   map[uint64]string{0x10: "f", 0x20: "g2", 0x40: "i"},
			remove: []uint64{0x30}, add: []uint64{0x40}, rename: map[uint64]string{0x20: "g2"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := diffBreakpoints(c.placed, c.want)
			if !reflect.DeepEqual(d.remove, c.remove) || !reflect.DeepEqual(d.add, c.add) || !reflect.DeepEqual(d.rename, c.rename) {
				t.Errorf("diff = %+v, want remove %v add %v rename %v", d, c.remove, c.add, c.rename)
			}
		})
	}
}
