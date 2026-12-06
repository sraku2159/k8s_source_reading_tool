package correlate

import (
	"sort"
	"strconv"

	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

// AStats は案A の検査の数。
type AStats struct {
	// ChildPOSTs は子 goroutine（slowStartBatch）で観測した Pod の作成の数。
	ChildPOSTs int
	// ParentMatched はそのうち、runtime.curg.parentGoid が囲む ReplicaSet の sync の goroutine の ID と一致した数。
	ParentMatched int
	// ParentReadable は parentGoid を Delve の式で読めたイベントの数。
	ParentReadable, ParentTotal int
}

// group は goroutine の ID だけでまとまったステップの集まり。
type group struct {
	id    int
	steps []int
}

// CorrelateA は案A（goroutine の ID と親の goroutine の ID）だけでステップをまとめる。
//
//   - worker の goroutine の中の、sync の入口から戻りまでを1つのまとまりにする。
//   - そのあいだに起こされた子 goroutine（parentGoid が worker の ID）のステップも同じまとまりに入れる。
//   - ハンドラの goroutine の中の、addDeployment から続く enqueue までを1つのまとまりにする。
//
// 送信ごとに、要るステップの種類を含むまとまりの数を Groups に、要るステップ6つを集めるのに要る
// まとまりの数を NeededGroups に入れる。
// 送信（kubectl の POST）とまとまりを結ぶ値は goroutine の ID にないので、
// どのまとまりがどの送信のものかは採点用の正解（Owner）で決める。
func CorrelateA(evs []event.Event, sent []Sent) ([]Trace, AStats) {
	sort.Slice(evs, func(i, j int) bool { return evs[i].Seq < evs[j].Seq })
	byseq := index(evs)
	var st AStats
	parent := func(ev event.Event) (int64, bool) {
		p, ok := ev.Vars["runtime.curg.parentGoid"]
		if !ok {
			return 0, false
		}
		n, err := strconv.ParseInt(p, 10, 64)
		return n, err == nil
	}
	for _, ev := range evs {
		if _, ok := ev.Vars["runtime.curg.parentGoid"]; ok {
			st.ParentTotal++
			if _, ok := parent(ev); ok {
				st.ParentReadable++
			}
		}
	}

	groupOf := map[int]int{} // seq -> group id
	var groups []group
	newGroup := func() int {
		groups = append(groups, group{id: len(groups) + 1})
		return len(groups)
	}
	put := func(g, seq int) {
		if _, ok := groupOf[seq]; ok {
			return
		}
		groupOf[seq] = g
		groups[g-1].steps = append(groups[g-1].steps, seq)
	}

	// worker の sync の範囲。
	type span struct {
		g          int
		gid        int64
		start, end int
	}
	var spans []span
	for i, ev := range evs {
		if ev.Point != "dcSync" && ev.Point != "rscSync" {
			continue
		}
		end := ev.Point + "End"
		g := newGroup()
		sp := span{g: g, gid: ev.GID, start: ev.Seq, end: 1 << 62}
		put(g, ev.Seq)
		for _, e := range evs[i+1:] {
			if e.GID == ev.GID && (e.Point == end || e.Point == ev.Point) {
				sp.end = e.Seq
				if e.Point == end {
					put(g, e.Seq)
				}
				break
			}
		}
		spans = append(spans, sp)
	}
	// 同じ goroutine で範囲に入るステップと、範囲の中で起こされた子 goroutine のステップ。
	firstSeq := map[int64]int{}
	for _, ev := range evs {
		if _, ok := firstSeq[ev.GID]; !ok {
			firstSeq[ev.GID] = ev.Seq
		}
	}
	for _, ev := range evs {
		for _, sp := range spans {
			if ev.Seq <= sp.start || ev.Seq >= sp.end {
				continue
			}
			if ev.GID == sp.gid {
				put(sp.g, ev.Seq)
				break
			}
			if p, ok := parent(ev); ok && p == sp.gid && firstSeq[ev.GID] > sp.start {
				put(sp.g, ev.Seq)
				break
			}
		}
	}
	// 子 goroutine の Pod の作成が、囲む ReplicaSet の sync の worker に結び付いたか。
	for _, ev := range evs {
		if ev.Point != "podCreate" {
			continue
		}
		st.ChildPOSTs++
		g, ok := groupOf[ev.Seq]
		if !ok {
			continue
		}
		head := byseq[groups[g-1].steps[0]]
		if p, ok := parent(ev); ok && head.Point == "rscSync" && p == head.GID {
			st.ParentMatched++
		}
	}
	// ハンドラのまとまり: addDeployment と、同じ goroutine で続く enqueue。
	for i, ev := range evs {
		if ev.Point != "dcAddDeployment" && ev.Point != "rscAddRS" && ev.Point != "rscAddPod" {
			continue
		}
		g := newGroup()
		put(g, ev.Seq)
		for _, e := range evs[i+1:] {
			if e.GID != ev.GID {
				continue
			}
			if e.Point == "dcEnqueue" {
				put(g, e.Seq)
			}
			break
		}
	}

	kind := func(ev event.Event) string {
		switch ev.Point {
		case "dcAddDeployment":
			return StepReceive
		case "dcSync":
			return StepSync
		case "restDo":
			if ev.Vars["r.verb"] == "POST" && ev.Vars["r.subresource"] == "" {
				switch ev.Vars["r.resource"] {
				case "replicasets":
					return StepRSPost
				case "pods":
					return StepPodPost
				}
			}
		}
		return ""
	}

	// 採点: 送信ごとに、その送信のもの（Owner）と分かるステップを含むまとまりを集める。
	// ハンドラのまとまりは、続く enqueue の変数（採点用）で送信を決める。
	ownerOfGroup := func(g group) string {
		for _, s := range g.steps {
			if o := Owner(byseq[s]); o != "?" && o != "" {
				return o
			}
		}
		return "?"
	}
	var traces []Trace
	for _, s := range sent {
		t := Trace{Sent: s, Groups: 0}
		best := 0
		// 要るステップを含むまとまりの、種類ごとの数。NeededGroups を数えるのに使う。
		type part struct {
			first int
			got   map[string]int
		}
		var parts []part
		for _, g := range groups {
			if ownerOfGroup(g) != s.Name {
				continue
			}
			sub := Trace{Sent: s, Steps: append([]int(nil), g.steps...)}
			finish(&sub, byseq, kind)
			if sub.Covered == 0 {
				continue
			}
			t.Groups++
			p := part{first: g.steps[0], got: map[string]int{}}
			for _, st := range g.steps {
				ev := byseq[st]
				if o := Owner(ev); o != "?" && o != s.Name {
					continue // ほかの送信か関係のない処理のステップ（finish で Foreign に数える）
				}
				if k := kind(ev); k != "" {
					p.got[k]++
				}
			}
			parts = append(parts, p)
			t.Steps = append(t.Steps, g.steps...)
			t.Foreign += sub.Foreign
			if sub.Covered > best {
				best = sub.Covered
			}
			for i := 1; i < len(g.steps); i++ {
				k := ByGoroutine
				if byseq[g.steps[i]].GID != byseq[g.steps[0]].GID {
					k = ByParentGoid
				}
				t.Links = append(t.Links, Link{From: g.steps[0], To: g.steps[i], Kind: k, Value: strconv.FormatInt(byseq[g.steps[0]].GID, 10)})
			}
		}
		sort.Slice(parts, func(i, j int) bool { return parts[i].first < parts[j].first })
		have := map[string]int{}
		for _, p := range parts {
			grew := false
			for k, n := range p.got {
				if have[k] < RequiredSteps[k] {
					have[k] = min(have[k]+n, RequiredSteps[k])
					grew = true
				}
			}
			if grew {
				t.NeededGroups++
			}
		}
		foreign := t.Foreign
		finish(&t, byseq, kind)
		t.Foreign = foreign
		// 1つのまとまりの中でつながった要るステップの数の最大を Covered にする。
		t.Covered = best
		traces = append(traces, t)
	}
	return traces, st
}
