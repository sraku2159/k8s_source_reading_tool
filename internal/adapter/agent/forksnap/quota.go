package forksnap

import (
	"maps"
	"slices"
)

// quota は、関数ごとのスナップショットの上限と、作ったスナップショットの数。値として扱い、変えるときは新しい quota を返す。
// 数は Session のあいだ続けて数え、上限を置き換えても数え直さない（上限を上げると、その差の分だけスナップショットを取る）。
type quota struct {
	limits map[string]int
	made   map[string]int
}

// withLimits は、上限を limits に置き換えた quota を返す。作った数はそのまま。
func (q quota) withLimits(limits map[string]int) quota {
	return quota{limits: maps.Clone(limits), made: q.made}
}

// counted は、関数 fn のスナップショットを1つ数えた quota を返す。
func (q quota) counted(fn string) quota {
	made := maps.Clone(q.made)
	if made == nil {
		made = map[string]int{}
	}
	made[fn]++
	return quota{limits: q.limits, made: made}
}

// exhausted は、関数 fn のスナップショットが上限に達したかを返す。上限のない（スナップショットを取る対象でない）関数は達しているとする。
func (q quota) exhausted(fn string) bool { return q.made[fn] >= q.limits[fn] }

// armable は、addrs（アドレスから関数の名前）のうち、上限に達していない関数のアドレスを返す。
func (q quota) armable(addrs map[uint64]string) map[uint64]string {
	out := make(map[uint64]string, len(addrs))
	for addr, fn := range addrs {
		if !q.exhausted(fn) {
			out[addr] = fn
		}
	}
	return out
}

// breakpointDiff は、置いている int3 を want に合わせるための変更。
type breakpointDiff struct {
	remove []uint64          // 外すアドレス
	add    []uint64          // 新しく置くアドレス
	rename map[uint64]string // 置いたまま、関数の名前だけ変えるアドレス
}

// diffBreakpoints は、置いている int3（アドレスから関数の名前）を want（アドレスから関数の名前）に合わせる変更を返す。
// アドレスはどれも実行中のアドレス。remove と add は小さい順に並べる。
func diffBreakpoints(placed, want map[uint64]string) breakpointDiff {
	d := breakpointDiff{rename: map[uint64]string{}}
	for addr := range placed {
		if _, keep := want[addr]; !keep {
			d.remove = append(d.remove, addr)
		}
	}
	for addr, name := range want {
		old, ok := placed[addr]
		switch {
		case !ok:
			d.add = append(d.add, addr)
		case old != name:
			d.rename[addr] = name
		}
	}
	slices.Sort(d.remove)
	slices.Sort(d.add)
	return d
}
