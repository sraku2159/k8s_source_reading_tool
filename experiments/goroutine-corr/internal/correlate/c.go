package correlate

import (
	"slices"
	"sort"
	"strconv"

	"kaidoku-dev/experiments/goroutine-corr/internal/audit"
	"kaidoku-dev/experiments/goroutine-corr/internal/event"
)

// 関連付けの根拠になった値の種類。
const (
	ByUIDRV      = "UID と resourceVersion"
	ByKey        = "キー"
	ByOwnerUID   = "OwnerReferences の UID"
	ByRV         = "resourceVersion"
	ByGoroutine  = "goroutine"
	ByParentGoid = "親の goroutine"
	ByAuditID    = "Audit-ID"
)

// CStats は案C の関連付けの検査の数。
type CStats struct {
	// HandlerLinks はハンドラから enqueue へのキーと前後関係による関連付けの数。
	HandlerLinks int
	// HandlerMismatch は、キーと前後関係だけで選んだ enqueue が、ハンドラと別の goroutine だった数。
	// ハンドラは同じ goroutine で queue.Add を呼ぶので、食い違いは誤った関連付けを表す。
	HandlerMismatch int
	// QueueLinks は enqueue から sync への関連付けの数。SameStop はそのうち、enqueue と sync が
	// Delve の同じ回の停止で観測され、前後が分からなかった数（前後関係だけの規則のとき）。
	QueueLinks, SameStop int
	// RVChecked は、ハンドラが受け取ったオブジェクト（Deployment か ReplicaSet）の resourceVersion と、
	// ハンドラから enqueue、sync とたどった先で sync が lister から読んだ同じオブジェクトの resourceVersion を
	// 比べた数。RVBackward はそのうち、sync が読んだ版のほうが古かった数。
	//
	// この検査は、仕組みの上で誤った関連付けを見つけられない。informer はキャッシュを更新してから
	// ハンドラに知らせる（client-go/tools/cache/controller.go の v1.36.0 の L639-L649）。関連付けは
	// ハンドラより後に始まった sync にしか結ばないので、誤った sync に結んでも、その sync が読む版は
	// ハンドラの版より古くならない。RVBackward は常に 0 になる。記録には、こうなることを確かめた値として残す。
	RVChecked, RVBackward int
}

// COptions は案C の規則の選び方。
type COptions struct {
	// GoroutineInCall が true なら、ハンドラから enqueue への関連付けに goroutine の ID を使う
	// （1回の関数の呼び出しの中だけ案A を組み合わせる）。false ならキーと前後関係だけを使う。
	GoroutineInCall bool
	// AddBranch が true なら、workqueue の Add の中の分岐（積んだ、まとめた、処理中だった）を観測した
	// tracepoint（qPushed、qMerged）を使って、enqueue を sync に結び付ける。
	AddBranch bool
}

// TraceCoalesce は送信1つのトレースでの workqueue のまとまり。
type TraceCoalesce struct {
	// Inferred は、1回の sync に結び付いた enqueue の数から数えた、まとまった enqueue の数。
	Inferred int
	// Observed は、workqueue の Add の中の「すでに積まれている」分岐を直接観測した数（正解）。
	Observed int
	// Counted は、Add の分岐を使わずに、キーごとの「Add の入口の数 - sync の入口の数」を足した数。
	// Add は dirty に入れる（#L244）かまとめる（#L236）かのどちらかで、dirty に入れた要素は Get で
	// ちょうど1回 sync されるので、記録の期間に Add と sync が収まっていれば、まとめた数に等しい。
	// 数そのものは #L236 の観測にも、enqueue をどの sync に結んだかにも依らない。ただし、数えるキーは、
	// 規則が組み立てたトレースに入った sync のキーから集める（coalesce）。この実験ではどちらの規則でも
	// 同じキー（Deployment と ReplicaSet のキー）が入るので、キーの選び方は比べた結果に影響しない。
	Counted int
}

// CorrelateC は案C（オブジェクトの UID、resourceVersion、workqueue のキーと前後関係）でトレースを組み立てる。
// opts の両方が false なら goroutine の ID は関連付けに使わない（検査の HandlerMismatch だけに使う）。
func CorrelateC(evs []event.Event, sent []Sent, opts COptions) ([]Trace, []TraceCoalesce, CStats) {
	sort.Slice(evs, func(i, j int) bool { return evs[i].Seq < evs[j].Seq })
	byseq := index(evs)
	var st CStats

	isRSKind := func(ev event.Event) bool {
		k, ok := ev.Vars["rsc.GroupVersionKind.Kind"]
		return !ok || k == "ReplicaSet"
	}
	key := func(ev event.Event) string { return v(ev, ".Namespace") + "/" + v(ev, ".ObjectMeta.Name") }

	// UID からキーを引く表。Deployment と ReplicaSet の両方を入れる。
	uidKey := map[string]string{}
	for _, ev := range evs {
		switch ev.Point {
		case "dcAddDeployment", "dcUpdateDeployment", "dcSyncGot", "rscAddRS", "rscSyncGot":
			uidKey[v(ev, ".ObjectMeta.UID")] = key(ev)
		}
	}

	// after は seq より後で cond を満たす最初のイベントを返す。
	after := func(seq int, cond func(event.Event) bool) (event.Event, bool) {
		i := sort.Search(len(evs), func(i int) bool { return evs[i].Seq > seq })
		for ; i < len(evs); i++ {
			if cond(evs[i]) {
				return evs[i], true
			}
		}
		return event.Event{}, false
	}
	// between は seq より後で、stop を満たすイベントの前までの、cond を満たすイベントを返す。
	between := func(seq int, stop, cond func(event.Event) bool) []event.Event {
		var out []event.Event
		i := sort.Search(len(evs), func(i int) bool { return evs[i].Seq > seq })
		for ; i < len(evs) && !stop(evs[i]); i++ {
			if cond(evs[i]) {
				out = append(out, evs[i])
			}
		}
		return out
	}

	adj := map[int][]Link{}
	add := func(from, to event.Event, kind, val string) {
		adj[from.Seq] = append(adj[from.Seq], Link{From: from.Seq, To: to.Seq, Kind: kind, Value: val})
	}
	enqueue := func(h event.Event, k string) {
		pure, ok := after(h.Seq, func(e event.Event) bool { return e.Point == "qAdd" && e.Vars["item"] == k })
		if !ok {
			return
		}
		st.HandlerLinks++
		if pure.GID != h.GID {
			st.HandlerMismatch++
		}
		if !opts.GoroutineInCall {
			add(h, pure, ByKey, k)
			return
		}
		if q, ok := after(h.Seq, func(e event.Event) bool { return e.Point == "qAdd" && e.GID == h.GID }); ok && q.Vars["item"] == k {
			add(h, q, ByGoroutine+" と "+ByKey, k)
		}
	}
	isSync := func(e event.Event) bool { return e.Point == "dcSync" || e.Point == "rscSync" }
	hasBranch := false
	for _, e := range evs {
		if e.Point == "qInsert" {
			hasBranch = true
			break
		}
	}
	// syncAfterStop は、stop の回より後の回で最初に始まった、キー k の sync を返す。
	// sync の tracepoint（関数の入口）はロックの外にある。分岐と同じ回に止まった sync は、分岐の行がロックを
	// 持っているあいだに止まったので、その前に Get した処理であり、除く。
	syncAfterStop := func(seq, stop int, k string) (event.Event, bool) {
		return after(seq, func(e event.Event) bool { return isSync(e) && e.Vars["key"] == k && e.Stop > stop })
	}
	// linkQueue は enqueue を sync に結び付ける。
	linkQueue := func(ev event.Event) {
		k := ev.Vars["item"]
		pure, ok := after(ev.Seq, func(e event.Event) bool { return isSync(e) && e.Vars["key"] == k })
		if ok {
			st.QueueLinks++
			if pure.Stop == ev.Stop {
				st.SameStop++
			}
		}
		if !opts.AddBranch || !hasBranch {
			if ok {
				add(ev, pure, ByKey, k)
			}
			return
		}
		// Add の中の分岐は queue のロックの中で動く。分岐で決まる行き先は次のとおり。
		//   - まとめた（qMerged）うえで、積まれたまま（qTouch）: 分岐の回より後に始まる最初の sync
		//   - まとめた（qMerged）が、処理中だった（qTouch なし）: Done が積み直した回より後の最初の sync
		//   - 新しく積んだ（qInsert のあと qPushed）: 分岐の回より後に始まる最初の sync
		//   - 処理中だった（qInsert のあと qPushed なし）: Done が積み直した回より後の最初の sync
		nextOf := func(e event.Event) (event.Event, bool) {
			n, ok := after(e.Seq, func(x event.Event) bool { return x.GID == e.GID })
			return n, ok && n.Vars["item"] == k
		}
		b, ok := nextOf(ev)
		if !ok || (b.Point != "qMerged" && b.Point != "qInsert") {
			return
		}
		follow := "qTouch"
		if b.Point == "qInsert" {
			follow = "qPushed"
		}
		anchor := b
		if f, ok := nextOf(b); ok && f.Point == follow {
			anchor = f
		} else {
			// 分岐と Done の積み直しはどちらも queue のロックの中の行なので、同じ回の停止には入らない。
			// このため、分岐より後に記録された最初の積み直しを、そのまま使える。
			r, ok := after(b.Seq, func(e event.Event) bool { return e.Point == "qRequeue" && e.Vars["item"] == k })
			if !ok {
				return
			}
			anchor = r
		}
		if s, ok := syncAfterStop(anchor.Seq, anchor.Stop, k); ok {
			add(ev, s, ByKey, k)
		}
	}

	for _, ev := range evs {
		switch ev.Point {
		case "dcAddDeployment":
			enqueue(ev, key(ev))
		case "dcUpdateDeployment":
			enqueue(ev, key(ev))
			uid, old := v(ev, ".ObjectMeta.UID"), ev.Vars["oldD.ObjectMeta.ResourceVersion"]
			// 変更の前の版を見たハンドラから、resourceVersion でつなぐ。
			for i := len(evs) - 1; i >= 0; i-- {
				p := evs[i]
				if p.Seq >= ev.Seq || (p.Point != "dcAddDeployment" && p.Point != "dcUpdateDeployment") {
					continue
				}
				if v(p, ".ObjectMeta.UID") == uid && v(p, ".ObjectMeta.ResourceVersion") == old {
					add(p, ev, ByRV, old)
					break
				}
			}
		case "dcAddReplicaSet":
			if k, ok := uidKey[ev.Vars["rs.ObjectMeta.OwnerReferences[0].UID"]]; ok {
				enqueue(ev, k)
			}
		case "rscAddRS":
			if isRSKind(ev) {
				enqueue(ev, key(ev))
			}
		case "rscAddPod":
			if k, ok := uidKey[ev.Vars["pod.ObjectMeta.OwnerReferences[0].UID"]]; ok && isRSKind(ev) {
				enqueue(ev, k)
			}
		case "dcRSCreated":
			uid, rv := ev.Vars["createdRS.ObjectMeta.UID"], ev.Vars["createdRS.ObjectMeta.ResourceVersion"]
			for _, e := range evs {
				if (e.Point == "dcAddReplicaSet" || (e.Point == "rscAddRS" && isRSKind(e))) &&
					v(e, ".ObjectMeta.UID") == uid && v(e, ".ObjectMeta.ResourceVersion") == rv {
					add(ev, e, ByUIDRV, uid+" "+rv)
				}
			}
		case "wroteAt":
			if ev.Vars["resource.Resource"] != "pods" {
				continue
			}
			owner, rv := ev.Vars["ownerUID"], ev.Vars["rv"]
			for _, e := range evs {
				if e.Point == "rscAddPod" && isRSKind(e) && v(e, ".ObjectMeta.ResourceVersion") == rv &&
					e.Vars["pod.ObjectMeta.OwnerReferences[0].UID"] == owner {
					add(ev, e, ByRV, rv)
				}
			}
		case "qAdd":
			linkQueue(ev)
		case "dcSync", "rscSync":
			k := ev.Vars["key"]
			got := "dcSyncGot"
			if ev.Point == "rscSync" {
				got = "rscSyncGot"
			}
			if g, ok := after(ev.Seq, func(e event.Event) bool { return e.Point == got && key(e) == k }); ok {
				add(ev, g, ByKey, k)
			}
		case "dcSyncGot", "rscSyncGot":
			uid := v(ev, ".ObjectMeta.UID")
			stop := func(e event.Event) bool { return e.Point == ev.Point && v(e, ".ObjectMeta.UID") == uid }
			var cond func(event.Event) bool
			if ev.Point == "dcSyncGot" {
				cond = func(e event.Event) bool {
					return e.Point == "dcRSCreated" && e.Vars["newRS.ObjectMeta.OwnerReferences[0].UID"] == uid
				}
			} else {
				cond = func(e event.Event) bool {
					return (e.Point == "wroteAt" && e.Vars["ownerUID"] == uid) ||
						(e.Point == "podCreate" && e.Vars["pod.ObjectMeta.OwnerReferences[0].UID"] == uid)
				}
			}
			for _, e := range between(ev.Seq, stop, cond) {
				add(ev, e, ByOwnerUID, uid)
			}
		}
	}

	checkRV(evs, adj, byseq, isRSKind, &st)

	kind := func(ev event.Event) string {
		switch ev.Point {
		case "dcAddDeployment":
			return StepReceive
		case "dcSync":
			return StepSync
		case "dcRSCreated":
			return StepRSPost
		case "wroteAt":
			if ev.Vars["resource.Resource"] == "pods" {
				return StepPodPost
			}
		}
		return ""
	}

	var traces []Trace
	var coal []TraceCoalesce
	for _, s := range sent {
		t := Trace{Sent: s}
		seen := map[int]bool{}
		var queue []int
		for _, ev := range evs {
			if ev.Point == "dcAddDeployment" && v(ev, ".ObjectMeta.UID") == s.UID && v(ev, ".ObjectMeta.ResourceVersion") == s.RV {
				t.Links = append(t.Links, Link{From: 0, To: ev.Seq, Kind: ByUIDRV, Value: s.UID + " " + s.RV})
				seen[ev.Seq] = true
				queue = append(queue, ev.Seq)
				break
			}
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			t.Steps = append(t.Steps, cur)
			for _, l := range adj[cur] {
				t.Links = append(t.Links, l)
				if !seen[l.To] {
					seen[l.To] = true
					queue = append(queue, l.To)
				}
			}
		}
		finish(&t, byseq, kind)
		if len(t.Steps) > 0 {
			t.Groups = 1
		}
		traces = append(traces, t)
		coal = append(coal, coalesce(evs, adj, seen, s.Name))
	}
	return traces, coal, st
}

// checkRV は、ハンドラ -> enqueue -> sync -> sync が読んだオブジェクト の関連付けの道を、resourceVersion で検査する。
func checkRV(evs []event.Event, adj map[int][]Link, byseq map[int]event.Event, isRSKind func(event.Event) bool, st *CStats) {
	rv := func(ev event.Event) (int, bool) {
		n, err := strconv.Atoi(v(ev, ".ObjectMeta.ResourceVersion"))
		return n, err == nil
	}
	to := func(from int, points ...string) []event.Event {
		var out []event.Event
		for _, l := range adj[from] {
			if e := byseq[l.To]; slices.Contains(points, e.Point) {
				out = append(out, e)
			}
		}
		return out
	}
	for _, h := range evs {
		var got string
		switch {
		case h.Point == "dcAddDeployment" || h.Point == "dcUpdateDeployment":
			got = "dcSyncGot"
		case h.Point == "rscAddRS" && isRSKind(h):
			got = "rscSyncGot"
		default:
			continue
		}
		hrv, ok := rv(h)
		if !ok {
			continue
		}
		for _, q := range to(h.Seq, "qAdd") {
			for _, s := range to(q.Seq, "dcSync", "rscSync") {
				for _, g := range to(s.Seq, got) {
					grv, ok := rv(g)
					if !ok || v(g, ".ObjectMeta.UID") != v(h, ".ObjectMeta.UID") {
						continue
					}
					st.RVChecked++
					if grv < hrv {
						st.RVBackward++
					}
				}
			}
		}
	}
}

// coalesce は、トレースに入った sync ごとに、結び付いた enqueue の数を数え、観測した値と比べる。
// enqueue は、トレースにたどり着かないもの（遅らせた enqueue やリトライなど）も数える。
func coalesce(evs []event.Event, adj map[int][]Link, seen map[int]bool, name string) TraceCoalesce {
	var c TraceCoalesce
	incoming := map[int]int{}
	// トレースに入った sync のキーを集め、そのキーのすべての sync で数える（トレースにたどり着かない
	// enqueue だけで始まった sync のまとまりも、正解の側では数えられるため）。
	keys := map[string]bool{}
	for s := range seen {
		if e, ok := findSeq(evs, s); ok && (e.Point == "dcSync" || e.Point == "rscSync") {
			keys[e.Vars["key"]] = true
		}
	}
	for _, e := range evs {
		if e.Point != "qAdd" || !keys[e.Vars["item"]] {
			continue
		}
		for _, l := range adj[e.Seq] {
			incoming[l.To]++
		}
	}
	for _, n := range incoming {
		if n > 1 {
			c.Inferred += n - 1
		}
	}
	for _, e := range evs {
		switch {
		case e.Point == "qAdd" && keys[e.Vars["item"]]:
			c.Counted++
		case (e.Point == "dcSync" || e.Point == "rscSync") && keys[e.Vars["key"]]:
			c.Counted--
		}
	}
	for _, e := range evs {
		if e.Point == "qMerged" && keys[e.Vars["item"]] && Owner(e) == name {
			c.Observed++
		}
	}
	return c
}

// PostMatch は、kube-controller-manager で観測した POST の結果（UID と resourceVersion）を、
// 監査ログの作成のレスポンスと突き合わせた数。
type PostMatch struct {
	RSTotal, RSMatched   int
	PodTotal, PodMatched int
}

// MatchPostsToAudit は、案C で観測した ReplicaSet と Pod の POST の結果を監査ログと突き合わせる。
// 一致すれば、kube-apiserver でのその POST の処理（Audit-ID）に結び付けられる。
func MatchPostsToAudit(evs []event.Event, entries []audit.Entry) PostMatch {
	var m PostMatch
	for _, ev := range evs {
		switch {
		case ev.Point == "dcRSCreated" && Owner(ev) != "":
			m.RSTotal++
			for _, e := range entries {
				if e.Verb == "create" && e.Resource == "replicasets" &&
					e.RespUID == ev.Vars["createdRS.ObjectMeta.UID"] && e.RespRV == ev.Vars["createdRS.ObjectMeta.ResourceVersion"] {
					m.RSMatched++
					break
				}
			}
		case ev.Point == "wroteAt" && ev.Vars["resource.Resource"] == "pods" && Owner(ev) != "":
			m.PodTotal++
			for _, e := range entries {
				if e.Verb == "create" && e.Resource == "pods" && e.OwnerUID == ev.Vars["ownerUID"] && e.RespRV == ev.Vars["rv"] {
					m.PodMatched++
					break
				}
			}
		}
	}
	return m
}

func findSeq(evs []event.Event, seq int) (event.Event, bool) {
	i := sort.Search(len(evs), func(i int) bool { return evs[i].Seq >= seq })
	if i < len(evs) && evs[i].Seq == seq {
		return evs[i], true
	}
	return event.Event{}, false
}
