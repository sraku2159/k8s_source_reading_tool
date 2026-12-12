package correlate

import (
	"strconv"
	"testing"
	"time"

	"kaidoku-dev/experiments/apiserver-etcd-corr/internal/event"
)

// rec は tracepoint の記録を作る。seq はプロセスごとの通し番号。
type rec struct {
	evs []event.Event
	seq map[string]int
}

func (r *rec) add(proc, point string, gid int64, vars map[string]string) {
	if r.seq == nil {
		r.seq = map[string]int{}
	}
	r.seq[proc]++
	r.evs = append(r.evs, event.Event{Proc: proc, Seq: r.seq[proc], Point: point, GID: gid, Time: time.Unix(int64(len(r.evs)), 0), Vars: vars})
}

func put(r *rec, gid int64, key, rev string, ok bool) {
	s := "false"
	if ok {
		s = "true"
	}
	r.add("apiserver", "asPut", gid, map[string]string{"key": key, "resp.Revision": rev, "resp.Succeeded": s})
}

func etcdTxn(r *rec, gid int64, key, rev string, ok bool) {
	s := "false"
	if ok {
		s = "true"
	}
	r.add("etcd", "etcdTxnRecv", gid, map[string]string{"string(r.Compare[0].Key)": key})
	r.add("etcd", "etcdTxnResp", gid, map[string]string{"resp.(*etcdserverpb.TxnResponse).Header.Revision": rev, "resp.(*etcdserverpb.TxnResponse).Succeeded": s})
}

func save(r *rec, key, rev string) {
	r.add("etcd", "etcdPut", 148, map[string]string{"string(key)": key, "tw.beginRev+1": rev})
}

func recv(r *rec, gid int64, key, rev string) {
	r.add("apiserver", "asWatchRecv", gid, map[string]string{"string(e.Kv.Key)": key, "e.Kv.ModRevision": rev})
}

const (
	dep = "/registry/deployments/default/d-1"
	rs  = "/registry/replicasets/default/d-1-rs"
	pod = "/registry/pods/default/d-1-rs-0"
	lse = "/registry/leases/kube-system/apiserver-x"
)

// realistic は実機で見た揺れを入れた記録を作る: 処理の入り混じり（受信の順と保存の順が違う）、関係のないリースの更新、
// 進み具合の通知（イベントのない Send）、2つのイベントを入れた Send、競合で失敗した binding の書き込みとそのやり直し。
func realistic() (*rec, []Write) {
	r := &rec{}
	// etcd の受信は handler の goroutine、保存は apply の goroutine。2つの書き込みが入り混じる
	r.add("etcd", "etcdTxnRecv", 2001, map[string]string{"string(r.Compare[0].Key)": dep})
	r.add("etcd", "etcdTxnRecv", 2002, map[string]string{"string(r.Compare[0].Key)": lse})
	save(r, dep, "10")
	save(r, lse, "11")
	r.add("etcd", "etcdTxnResp", 2002, map[string]string{"resp.(*etcdserverpb.TxnResponse).Header.Revision": "11", "resp.(*etcdserverpb.TxnResponse).Succeeded": "true"})
	r.add("etcd", "etcdTxnResp", 2001, map[string]string{"resp.(*etcdserverpb.TxnResponse).Header.Revision": "10", "resp.(*etcdserverpb.TxnResponse).Succeeded": "true"})
	put(r, 501, lse, "11", true)
	put(r, 500, dep, "10", true)
	// 進み具合の通知（イベントなし）
	r.add("etcd", "etcdWatchSend", 781, map[string]string{"len(m.Events)": "0", "m.WatchId": "-1"})
	r.add("etcd", "etcdWatchSend", 781, map[string]string{"len(m.Events)": "1", "m.WatchId": "0", "string(m.Events[0].Kv.Key)": dep, "m.Events[0].Kv.ModRevision": "10"})
	r.add("etcd", "etcdWatchSend", 790, map[string]string{"len(m.Events)": "1", "m.WatchId": "0", "string(m.Events[0].Kv.Key)": lse, "m.Events[0].Kv.ModRevision": "11"})
	recv(r, 1876, dep, "10")
	recv(r, 1900, lse, "11")
	// ReplicaSet と Pod の作成。Pod の watch の通知は、ReplicaSet の通知と1つの Send にまとまる（別の goroutine に届く）
	etcdTxn(r, 2003, rs, "12", true)
	save(r, rs, "12")
	put(r, 502, rs, "12", true)
	etcdTxn(r, 2004, pod, "13", true)
	save(r, pod, "13")
	put(r, 503, pod, "13", true)
	r.add("etcd", "etcdWatchSend", 383, map[string]string{"len(m.Events)": "2", "m.WatchId": "0",
		"string(m.Events[0].Kv.Key)": rs, "m.Events[0].Kv.ModRevision": "12",
		"string(m.Events[1].Kv.Key)": pod, "m.Events[1].Kv.ModRevision": "13"})
	recv(r, 1987, rs, "12")
	recv(r, 872, pod, "13")
	// 別の書き手（例: kubelet）が Pod を rev 14 で書いた直後に、binding の Txn が競合で失敗する。
	// 失敗した Txn の応答の revision は、その時点の etcd の revision（14）で、別の書き手の保存（pod@14）と同じ値になる。
	etcdTxn(r, 2005, pod, "14", true)
	save(r, pod, "14")
	etcdTxn(r, 2006, pod, "14", false)
	put(r, 504, pod, "14", false)
	// binding のやり直しは成功する
	etcdTxn(r, 2007, pod, "15", true)
	save(r, pod, "15")
	put(r, 504, pod, "15", true)
	r.add("etcd", "etcdWatchSend", 383, map[string]string{"len(m.Events)": "1", "m.WatchId": "0", "string(m.Events[0].Kv.Key)": pod, "m.Events[0].Kv.ModRevision": "15"})
	recv(r, 872, pod, "15")
	// 1つの Txn で2つのキーを書くと、2つのイベントは同じ revision（main）を持つ（etcd の Txn の仕様。Kubernetes の
	// 書き込みは1キーだが、同じ etcd を使うほかのクライアントは書ける）。revision だけでは区別できない
	etcdTxn(r, 2008, dep+"-x", "16", true)
	save(r, dep+"-x", "16")
	save(r, "/other/a", "16")
	put(r, 505, dep+"-x", "16", true)
	r.add("etcd", "etcdWatchSend", 781, map[string]string{"len(m.Events)": "2", "m.WatchId": "0",
		"string(m.Events[0].Kv.Key)": dep + "-x", "m.Events[0].Kv.ModRevision": "16",
		"string(m.Events[1].Kv.Key)": "/other/a", "m.Events[1].Kv.ModRevision": "16"})
	recv(r, 1876, dep+"-x", "16")
	recv(r, 1876, "/other/a", "16")
	writes := []Write{
		{Kind: "deployment", Key: dep, RV: "10"},
		{Kind: "deployment", Key: dep + "-x", RV: "16"},
		{Kind: "replicaset", Key: rs, RV: "12"},
		{Kind: "pod", Key: pod, RV: "13"},
		{Kind: "binding", Key: pod, RV: "15"},
	}
	return r, writes
}

func TestKeyRevConnectsEveryWriteAndWatch(t *testing.T) {
	r, writes := realistic()
	steps := Steps(r.evs)
	rows := Score(writes, steps, KeyRev(steps))
	for _, row := range rows {
		if row.ASFound != row.N || row.Recv != row.N || row.Save != row.N || row.Watch != row.N {
			t.Errorf("%s: %+v", row.Kind, row)
		}
	}
}

func TestKeyRevDoesNotLinkFailedTxn(t *testing.T) {
	r, _ := realistic()
	steps := Steps(r.evs)
	byID := map[string]Step{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	for _, l := range KeyRev(steps) {
		f, to := byID[l.From], byID[l.To]
		if (f.Kind == ASWrite && !f.Succeeded) || (to.Kind == EtcdRecv && !to.Succeeded) {
			t.Errorf("failed txn linked: %+v -> %+v", f, to)
		}
	}
}

func TestKeyRevIgnoresUnrelatedSteps(t *testing.T) {
	r, _ := realistic()
	steps := Steps(r.evs)
	byID := map[string]Step{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	for _, l := range KeyRev(steps) {
		if (byID[l.From].Key == lse) != (byID[l.To].Key == lse) {
			t.Errorf("lease linked to a sent write: %+v", l)
		}
	}
}

// 2つの watcher が同じキーを見ているとき、キーと revision ではどちらの Send がどちらの受信か決まらない。
// 採点では「正しくないか2つ以上」に数える（この規則の限界を、テストで固定しておく）。
func TestKeyRevReportsDuplicateWatchersAsAmbiguous(t *testing.T) {
	r := &rec{}
	etcdTxn(r, 1, dep, "10", true)
	save(r, dep, "10")
	put(r, 500, dep, "10", true)
	for _, g := range []int64{781, 782} {
		r.add("etcd", "etcdWatchSend", g, map[string]string{"len(m.Events)": "1", "string(m.Events[0].Kv.Key)": dep, "m.Events[0].Kv.ModRevision": "10"})
	}
	recv(r, 1876, dep, "10")
	recv(r, 1877, dep, "10")
	steps := Steps(r.evs)
	rows := Score([]Write{{Kind: "deployment", Key: dep, RV: "10"}}, steps, KeyRev(steps))
	if rows[0].WBad != 1 || rows[0].Recv != 1 || rows[0].Save != 1 {
		t.Errorf("%+v", rows[0])
	}
}

func header(r *rec, gid int64, method, tp string) {
	r.add("apiserver", "asGrpcHeader", gid, map[string]string{"callHdr.Method": method, "md": `google.golang.org/grpc/metadata.MD ["client-api-version": ["3.6"], "traceparent": ["` + tp + `"], ]`})
}

func md(r *rec, gid int64, method, tp string) {
	r.add("etcd", "etcdUnaryMD", gid, map[string]string{"info.FullMethod": method, "md": `google.golang.org/grpc/metadata.MD [":authority": ["127.0.0.1:2379"], "traceparent": ["` + tp + `"], ]`})
}

// 案B の規則: 同じ goroutine で Range のあとに Txn を送り、競合で Txn をやり直す。2つの書き込みが入り混じる。
func TestTraceparentFollowsTheLatestTxnHeaderOnTheGoroutine(t *testing.T) {
	r := &rec{}
	header(r, 600, "/etcdserverpb.KV/Range", "00-aa-01-00")
	header(r, 600, TxnMethod, "00-aa-02-00")
	header(r, 601, TxnMethod, "00-bb-00-00") // 1回目の試行（etcd に届かなかった）。gRPC の再試行で2回目のヘッダーを作る
	header(r, 601, TxnMethod, "00-bb-01-00")
	md(r, 3001, "/etcdserverpb.KV/Range", "00-aa-01-00")
	md(r, 3002, TxnMethod, "00-bb-01-00")
	md(r, 3003, TxnMethod, "00-aa-02-00")
	r.add("etcd", "etcdTxnRecv", 3003, map[string]string{"string(r.Compare[0].Key)": pod})
	r.add("etcd", "etcdTxnRecv", 3002, map[string]string{"string(r.Compare[0].Key)": dep})
	put(r, 600, pod, "20", false) // 競合
	put(r, 601, dep, "21", true)
	header(r, 600, TxnMethod, "00-aa-03-00")
	md(r, 3004, TxnMethod, "00-aa-03-00")
	r.add("etcd", "etcdTxnRecv", 3004, map[string]string{"string(r.Compare[0].Key)": pod})
	put(r, 600, pod, "22", true)
	steps := Steps(r.evs)
	byID := map[string]Step{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	got := map[string]string{} // apiserver の書き込みの rev → etcd の受信の goroutine と traceparent
	for _, l := range Traceparent(steps) {
		f, to := byID[l.From], byID[l.To]
		got[f.Key+"@"+itoa(f.Rev)] += itoa(to.GID) + "=" + l.Value + " "
	}
	want := map[string]string{
		pod + "@20": "3003=00-aa-02-00 ",
		dep + "@21": "3002=00-bb-01-00 ",
		pod + "@22": "3004=00-aa-03-00 ",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("extra links: %v", got)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// 案C の変形: sendLoop の、イベントごとの行で止める。1つの応答に2つのイベントがあれば2回止まる。
func TestKeyRevWithPerEventSendLoopPoint(t *testing.T) {
	r := &rec{}
	etcdTxn(r, 1, rs, "12", true)
	save(r, rs, "12")
	put(r, 500, rs, "12", true)
	etcdTxn(r, 2, pod, "13", true)
	save(r, pod, "13")
	put(r, 501, pod, "13", true)
	for i, k := range []string{rs, pod} {
		r.add("etcd", "etcdWatchEvent", 383, map[string]string{"wresp.WatchID": "0", "i": strconv.Itoa(i),
			"string(evs[i].Kv.Key)": k, "evs[i].Kv.ModRevision": strconv.Itoa(12 + i)})
	}
	recv(r, 1987, rs, "12")
	recv(r, 872, pod, "13")
	steps := Steps(r.evs)
	for _, row := range Score([]Write{{Kind: "replicaset", Key: rs, RV: "12"}, {Kind: "pod", Key: pod, RV: "13"}}, steps, KeyRev(steps)) {
		if row.Watch != 1 {
			t.Errorf("%+v", row)
		}
	}
}
