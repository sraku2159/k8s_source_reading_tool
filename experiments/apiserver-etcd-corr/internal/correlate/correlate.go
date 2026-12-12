// Package correlate は、kube-apiserver と etcd の tracepoint の記録からステップを作り、
// 案ごとの規則でステップどうしを関連付ける。
//
// 規則は2つ。
//   - keyrev（案A、案C）: etcd のキーと revision の一致。書き込みは、成功した書き込み（Succeeded が true）だけを関連付ける。
//   - traceparent（案B）: gRPC のメタデータの traceparent の一致。kube-apiserver の側は、書き込みと同じ goroutine で
//     その直前に作った Txn のヘッダー、etcd の側は、メタデータを読んだ goroutine の次の Txn の受信につなぐ。
package correlate

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"kaidoku-dev/experiments/apiserver-etcd-corr/internal/event"
)

// ステップの種類。
const (
	ASWrite     = "apiserver-write"       // kube-apiserver から etcd への書き込み（OptimisticPut の戻り）
	ASHeader    = "apiserver-grpc-header" // kube-apiserver が gRPC のヘッダーを作った
	ASWatchRecv = "apiserver-watch-recv"  // kube-apiserver が watch の通知を受けた（parseEvent）
	EtcdMD      = "etcd-md"               // etcd が unary の RPC のメタデータを読んだ
	EtcdRecv    = "etcd-recv"             // etcd が Txn を受けた（応答の revision 付き）
	EtcdSave    = "etcd-save"             // etcd の mvcc が保存した
	EtcdWatch   = "etcd-watch"            // etcd が watch の通知を出した（notify または Send）
)

// TxnMethod は etcd の Txn の gRPC のメソッド名。
const TxnMethod = "/etcdserverpb.KV/Txn"

// Step はトレースのステップの候補。
type Step struct {
	ID        string    `json:"id"`
	Proc      string    `json:"proc"`
	Kind      string    `json:"kind"`
	Seq       int       `json:"seq"`
	GID       int64     `json:"gid"`
	Time      time.Time `json:"time"`
	Key       string    `json:"key,omitempty"`
	Rev       int64     `json:"rev,omitempty"`
	Succeeded bool      `json:"succeeded,omitempty"`
	Method    string    `json:"method,omitempty"`
	Trace     string    `json:"trace,omitempty"`
	WatchID   string    `json:"watchId,omitempty"`
	Point     string    `json:"point"`
}

// Link は2つのステップの関連付けと、その根拠になった値。
type Link struct {
	From, To string
	Basis    string // keyrev、traceparent
	Value    string
}

var traceRE = regexp.MustCompile(`"traceparent": \["([^"]+)"\]`)

func atoi(s string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func traceparent(md string) string {
	if m := traceRE.FindStringSubmatch(md); m != nil {
		return m[1]
	}
	return ""
}

// Steps は tracepoint の記録からステップを作る。etcd の Txn の受信は、同じ goroutine の次の応答（etcdTxnResp）の
// revision と結果を持たせる。etcd の Send は、応答に入ったイベントごとにステップを作り、イベントのない応答（進み具合の通知、
// watch の作成の応答）は捨てる。
func Steps(evs []event.Event) []Step {
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].Proc != evs[j].Proc {
			return evs[i].Proc < evs[j].Proc
		}
		return evs[i].Seq < evs[j].Seq
	})
	var steps []Step
	pendingRecv := map[int64]int{} // etcd の goroutine → まだ応答の付いていない受信のステップの添字
	add := func(s Step) int {
		s.ID = fmt.Sprintf("%s/%d/%d", s.Proc, s.Seq, len(steps))
		steps = append(steps, s)
		return len(steps) - 1
	}
	for _, e := range evs {
		v := e.Vars
		base := Step{Proc: e.Proc, Seq: e.Seq, GID: e.GID, Time: e.Time, Point: e.Point}
		switch e.Point {
		case "asPut":
			base.Kind, base.Key, base.Rev, base.Succeeded = ASWrite, v["key"], atoi(v["resp.Revision"]), v["resp.Succeeded"] == "true"
			add(base)
		case "asGrpcHeader":
			base.Kind, base.Method, base.Trace = ASHeader, v["callHdr.Method"], traceparent(v["md"])
			add(base)
		case "asWatchRecv":
			base.Kind, base.Key, base.Rev = ASWatchRecv, v["string(e.Kv.Key)"], atoi(v["e.Kv.ModRevision"])
			add(base)
		case "etcdUnaryMD":
			base.Kind, base.Method, base.Trace = EtcdMD, v["info.FullMethod"], traceparent(v["md"])
			add(base)
		case "etcdTxnRecv":
			base.Kind, base.Key = EtcdRecv, v["string(r.Compare[0].Key)"]
			pendingRecv[e.GID] = add(base)
		case "etcdTxnResp":
			if i, ok := pendingRecv[e.GID]; ok {
				steps[i].Rev = atoi(v["resp.(*etcdserverpb.TxnResponse).Header.Revision"])
				steps[i].Succeeded = v["resp.(*etcdserverpb.TxnResponse).Succeeded"] == "true"
				delete(pendingRecv, e.GID)
			}
		case "etcdPut":
			base.Kind, base.Key, base.Rev = EtcdSave, v["string(key)"], atoi(v["tw.beginRev+1"])
			add(base)
		case "etcdNotify":
			base.Kind, base.Key, base.Rev = EtcdWatch, v["string(evs[0].Kv.Key)"], atoi(v["rev"])
			add(base)
		case "etcdWatchEvent": // sendLoop の、応答に入れるイベントごとの行（イベントのない応答では止まらない）
			base.Kind, base.WatchID = EtcdWatch, v["wresp.WatchID"]
			base.Key, base.Rev = v["string(evs[i].Kv.Key)"], atoi(v["evs[i].Kv.ModRevision"])
			add(base)
		case "etcdWatchSend":
			n := int(atoi(v["len(m.Events)"]))
			for i := 0; i < n && i < 3; i++ {
				s := base
				s.Kind, s.WatchID = EtcdWatch, v["m.WatchId"]
				s.Key = v[fmt.Sprintf("string(m.Events[%d].Kv.Key)", i)]
				s.Rev = atoi(v[fmt.Sprintf("m.Events[%d].Kv.ModRevision", i)])
				add(s)
			}
		}
	}
	return steps
}

type kr struct {
	key string
	rev int64
}

// KeyRev は etcd のキーと revision の一致で関連付ける（案A、案C）。
func KeyRev(steps []Step) []Link {
	idx := map[string]map[kr][]Step{}
	for _, s := range steps {
		if s.Key == "" || s.Rev == 0 {
			continue
		}
		if (s.Kind == ASWrite || s.Kind == EtcdRecv) && !s.Succeeded {
			continue // 失敗した Txn の revision は、その時点の etcd の revision で、書き込みの revision ではない
		}
		if idx[s.Kind] == nil {
			idx[s.Kind] = map[kr][]Step{}
		}
		k := kr{s.Key, s.Rev}
		idx[s.Kind][k] = append(idx[s.Kind][k], s)
	}
	var links []Link
	pair := func(from, to string) {
		for k, fs := range idx[from] {
			for _, f := range fs {
				for _, t := range idx[to][k] {
					links = append(links, Link{From: f.ID, To: t.ID, Basis: "keyrev", Value: fmt.Sprintf("%s@%d", k.key, k.rev)})
				}
			}
		}
	}
	pair(ASWrite, EtcdRecv)
	pair(ASWrite, EtcdSave)
	pair(EtcdSave, EtcdWatch)
	pair(EtcdWatch, ASWatchRecv)
	return sortLinks(links)
}

// Traceparent は gRPC のメタデータの traceparent の一致で関連付ける（案B）。
func Traceparent(steps []Step) []Link {
	lastHeader := map[int64]Step{} // kube-apiserver の goroutine → 直前の Txn のヘッダー
	asTrace := map[string]Step{}   // traceparent → kube-apiserver の書き込み
	lastMD := map[int64]Step{}     // etcd の goroutine → 直前の Txn のメタデータ
	var links []Link
	var recvs []Step
	for _, s := range steps { // Steps はプロセスごとに Seq の順に並べてある
		switch s.Kind {
		case ASHeader:
			if s.Method == TxnMethod && s.Trace != "" {
				lastHeader[s.GID] = s
			}
		case ASWrite:
			if h, ok := lastHeader[s.GID]; ok {
				asTrace[h.Trace] = s
				delete(lastHeader, s.GID)
			}
		case EtcdMD:
			if s.Method == TxnMethod && s.Trace != "" {
				lastMD[s.GID] = s
			}
		case EtcdRecv:
			if m, ok := lastMD[s.GID]; ok {
				r := s
				r.Trace = m.Trace
				recvs = append(recvs, r)
				delete(lastMD, s.GID)
			}
		}
	}
	for _, r := range recvs {
		if w, ok := asTrace[r.Trace]; ok {
			links = append(links, Link{From: w.ID, To: r.ID, Basis: "traceparent", Value: r.Trace})
		}
	}
	return sortLinks(links)
}

func sortLinks(l []Link) []Link {
	sort.Slice(l, func(i, j int) bool {
		if l[i].From != l[j].From {
			return l[i].From < l[j].From
		}
		return l[i].To < l[j].To
	})
	return l
}
