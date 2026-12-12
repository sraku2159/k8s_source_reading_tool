package builtin_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// ---- 0002: kube-controller-manager の行（#89 の13か所） ----

// kcm の goroutine。informer の handler は登録ごとに1つの goroutine で動き、worker は controller ごとに複数ある。
const (
	gDeployInformer = 10 // Deployment controller の Deployment の handler
	gDCRSInformer   = 11 // Deployment controller の ReplicaSet の handler
	gRSCRSInformer  = 12 // ReplicaSet controller の ReplicaSet の handler
	gRSCPodInformer = 13 // ReplicaSet controller の Pod の handler
	gDCWorker1      = 20
	gDCWorker2      = 21
	gRSCWorker1     = 30
	gRSCWorker2     = 31
	gOther          = 50 // 関係のない controller
)

// kcmScenario は、Deployment を1つ作ったときの kube-controller-manager の記録に、実機で起きる揺れを入れたもの。
//   - 関係のないキーの追加と sync が入り混じる。
//   - Deployment の sync の最中に、ReplicaSet の handler と Deployment の更新の handler が同じキーを追加する
//     （待ちに入れたが処理中なので積まない、まとめたが処理中なので Touch しない）。Done の積み直しのあとの2回目の sync
//     で処理する。
//   - 作った ReplicaSet の通知を、作成の応答の行より先に handler が受け取る。
//   - ReplicaSet の sync の最中に Pod の handler が2回追加する（1回目は待ちに入れ、2回目はまとめて Touch する）。
//   - 持ち主が見つからない ReplicaSet と Pod の handler の行の次に、同じ goroutine で別の Add がある。
//   - Deployment controller が ReplicaSet を書き込んだ resourceVersion の記録（Pod ではない）。
//
// 返す表は、名前からイベントの添字への表。
func kcmScenario(r *rec, branch bool) map[string]int {
	ix := map[string]int{}
	at := func(name string, i int) {
		if _, dup := ix[name]; dup {
			panic("duplicate event name " + name)
		}
		ix[name] = i
	}
	obj := func(uid, ns, name, rv string, more ...string) []string {
		return append([]string{"uid", uid, "namespace", ns, "name", name, "resourceVersion", rv}, more...)
	}
	// add は workqueue の Add の入口と、branch のときは中の分岐の行を記録する。how は "push"（待ちに入れて積む）、
	// "insert"（待ちに入れたが処理中）、"touch"（まとめて Touch）、"merged"（まとめたが処理中）。
	add := func(name, truth string, gid domain.GoroutineID, key, how string) {
		at(name, r.add(truth, kcm, builtin.ProbeKCMWorkqueueAdd, gid, "key", key))
		if !branch {
			return
		}
		switch how {
		case "push", "insert":
			at(name+".insert", r.add(truth, kcm, builtin.ProbeKCMWorkqueueInsert, gid, "key", key))
			if how == "push" {
				at(name+".push", r.add(truth, kcm, builtin.ProbeKCMWorkqueuePush, gid, "key", key))
			}
		case "touch", "merged":
			at(name+".merged", r.add(truth, kcm, builtin.ProbeKCMWorkqueueMerged, gid, "key", key))
			if how == "touch" {
				at(name+".touch", r.add(truth, kcm, builtin.ProbeKCMWorkqueueTouch, gid, "key", key))
			}
		}
	}
	requeue := func(name, truth string, gid domain.GoroutineID, key string) {
		if branch {
			at(name, r.add(truth, kcm, builtin.ProbeKCMWorkqueueRequeue, gid, "key", key))
		}
	}
	const web, rs, db = "default/web", "default/web-abc", "default/db"

	// Deployment の作成の通知と handler。
	at("watch.d100", r.add("web", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 900, "key", "/registry/deployments/default/web", "revision", "100"))
	at("dAdd", r.add("web", kcm, builtin.ProbeKCMDeploymentAddEvent, gDeployInformer, obj("d1", "default", "web", "100")...))
	add("add1", "web", gDeployInformer, web, "push")
	// 関係のないキー。
	add("dbAdd", "db", gOther, db, "push")
	at("sync1", r.add("web", kcm, builtin.ProbeKCMDeploymentSync, gDCWorker1, "key", web))
	at("got1", r.add("web", kcm, builtin.ProbeKCMDeploymentSyncGot, gDCWorker1, obj("d1", "default", "web", "100")...))
	at("dbSync", r.add("db", kcm, builtin.ProbeKCMDeploymentSync, gDCWorker2, "key", db))
	at("dbGot", r.add("db", kcm, builtin.ProbeKCMDeploymentSyncGot, gDCWorker2, obj("d9", "default", "db", "90")...))
	requeue("dbRequeue", "", gDCWorker2, "default/never") // 処理中に追加のなかった別のキーの積み直しは、どこにも結ばない。
	// 作った ReplicaSet の通知を、作成の応答の行より先に2つの controller の handler が受け取る。
	at("watch.r101", r.add("web", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 901, "key", "/registry/replicasets/default/web-abc", "revision", "101"))
	at("dcRSAdd", r.add("web", kcm, builtin.ProbeKCMDeploymentRSAddEvent, gDCRSInformer, obj("r1", "default", "web-abc", "101", "ownerUID", "d1")...))
	add("add2", "web", gDCRSInformer, web, "insert") // sync1 の最中なので積まない
	at("created", r.add("web", kcm, builtin.ProbeKCMReplicaSetCreated, gDCWorker1, "namespace", "default", "name", "web-abc", "ownerUID", "d1", "uid", "r1", "resourceVersion", "101"))
	at("rsWrote", r.add("", kcm, builtin.ProbeKCMWroteAt, gDCWorker1, "namespace", "default", "name", "web", "ownerUID", "d1", "resource", "replicasets", "resourceVersion", "101"))
	at("rscRSAdd", r.add("web", kcm, builtin.ProbeKCMReplicaSetAddEvent, gRSCRSInformer, obj("r1", "default", "web-abc", "101", "ownerUID", "d1")...))
	add("add3", "web", gRSCRSInformer, rs, "push")
	// Deployment の状態の更新の通知。まだ sync1 の最中なので、まとめるが Touch しない。
	at("watch.d102", r.add("web", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 900, "key", "/registry/deployments/default/web", "revision", "102"))
	at("dUpdate", r.add("web", kcm, builtin.ProbeKCMDeploymentUpdateEvent, gDeployInformer, obj("d1", "default", "web", "102")...))
	add("add4", "web", gDeployInformer, web, "merged")
	requeue("requeue1", "web", gDCWorker1, web) // sync1 の Done
	at("sync2", r.add("web", kcm, builtin.ProbeKCMDeploymentSync, gDCWorker2, "key", web))
	at("got2", r.add("web", kcm, builtin.ProbeKCMDeploymentSyncGot, gDCWorker2, obj("d1", "default", "web", "102")...))
	// ReplicaSet の sync と、Pod の作成。Pod は別の goroutine で作る。
	at("rsSync1", r.add("web", kcm, builtin.ProbeKCMReplicaSetSync, gRSCWorker1, "key", rs))
	at("rsGot1", r.add("web", kcm, builtin.ProbeKCMReplicaSetSyncGot, gRSCWorker1, obj("r1", "default", "web-abc", "101")...))
	at("create.a", r.add("web", kcm, builtin.ProbeKCMCreatePods, 40, "namespace", "default", "generateName", "web-abc-", "ownerUID", "r1"))
	at("create.b", r.add("web", kcm, builtin.ProbeKCMCreatePods, 41, "namespace", "default", "generateName", "web-abc-", "ownerUID", "r1"))
	at("wrote.a", r.add("web", kcm, builtin.ProbeKCMWroteAt, 40, "namespace", "default", "name", "web-abc", "ownerUID", "r1", "resource", "pods", "resourceVersion", "103"))
	at("watch.p103", r.add("web", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 902, "key", "/registry/pods/default/web-abc-a", "revision", "103"))
	at("podAdd.a", r.add("web", kcm, builtin.ProbeKCMReplicaSetPodAddEvent, gRSCPodInformer, obj("p1", "default", "web-abc-a", "103", "ownerUID", "r1")...))
	add("add5", "web", gRSCPodInformer, rs, "insert") // rsSync1 の最中
	at("wrote.b", r.add("web", kcm, builtin.ProbeKCMWroteAt, 41, "namespace", "default", "name", "web-abc", "ownerUID", "r1", "resource", "pods", "resourceVersion", "104"))
	// 持ち主が見つからない Pod の handler の行の次に、同じ goroutine で別のキーの Add（削除の handler など）がある。
	at("orphanPod", r.add("orphan", kcm, builtin.ProbeKCMReplicaSetPodAddEvent, gRSCPodInformer, obj("p9", "default", "x", "200", "ownerUID", "gone")...))
	add("addX", "other", gRSCPodInformer, "default/other", "push")
	requeue("requeue2", "web", gRSCWorker1, rs) // rsSync1 の Done
	at("watch.p104", r.add("web", apiserver, builtin.ProbeAPIServerEtcdWatchRecv, 902, "key", "/registry/pods/default/web-abc-b", "revision", "104"))
	at("podAdd.b", r.add("web", kcm, builtin.ProbeKCMReplicaSetPodAddEvent, gRSCPodInformer, obj("p2", "default", "web-abc-b", "104", "ownerUID", "r1")...))
	add("add6", "web", gRSCPodInformer, rs, "touch") // 積み直されて待っているので、まとめて Touch する
	// 持ち主が見つからない ReplicaSet の handler の行の次に、同じ goroutine で Deployment のキーの Add（更新の handler）がある。
	at("ghostRS", r.add("ghost", kcm, builtin.ProbeKCMDeploymentRSAddEvent, gDCRSInformer, obj("r9", "default", "web-old", "205", "ownerUID", "gone")...))
	add("add7", "web-late", gDCRSInformer, web, "push")
	at("rsSync2", r.add("web", kcm, builtin.ProbeKCMReplicaSetSync, gRSCWorker2, "key", rs))
	r.events[len(r.events)-1].Time = r.events[len(r.events)-2].Time // 時刻が直前と同じ（観測の時刻の分解能）
	at("rsGot2", r.add("web", kcm, builtin.ProbeKCMReplicaSetSyncGot, gRSCWorker2, obj("r1", "default", "web-abc", "104")...))
	at("sync3", r.add("web-late", kcm, builtin.ProbeKCMDeploymentSync, gDCWorker1, "key", web))
	return ix
}

func linkSet(links []link) map[[2]int]bool {
	out := map[[2]int]bool{}
	for _, l := range links {
		out[[2]int{l.from, l.to}] = true
	}
	return out
}

func checkExact(t *testing.T, r *rec, ix map[string]int, links []link, want [][2]string) {
	t.Helper()
	name := map[int]string{}
	for n, i := range ix {
		name[i] = n
	}
	got := linkSet(links)
	for _, w := range want {
		a, ok1 := ix[w[0]]
		b, ok2 := ix[w[1]]
		if !ok1 || !ok2 {
			t.Fatalf("unknown event in want: %v", w)
		}
		if !got[[2]int{a, b}] {
			t.Errorf("missing link %s -> %s", w[0], w[1])
		}
		delete(got, [2]int{a, b})
	}
	var extra []string
	for k := range got {
		extra = append(extra, fmt.Sprintf("%s -> %s", name[k[0]], name[k[1]]))
	}
	slices.Sort(extra)
	for _, e := range extra {
		t.Errorf("unexpected link %s", e)
	}
}

// kcmCommon は、分岐の行の有無によらない関連付け。
var kcmCommon = [][2]string{
	// kube-apiserver の watch の受信から handler へ（resourceVersion）。
	{"watch.d100", "dAdd"}, {"watch.r101", "dcRSAdd"}, {"watch.r101", "rscRSAdd"}, {"watch.d102", "dUpdate"},
	{"watch.p103", "podAdd.a"}, {"watch.p104", "podAdd.b"},
	// handler から、同じ goroutine の次の Add へ。
	{"dAdd", "add1"}, {"dcRSAdd", "add2"}, {"rscRSAdd", "add3"}, {"dUpdate", "add4"}, {"podAdd.a", "add5"}, {"podAdd.b", "add6"},
	// sync の入口から、キャッシュから読んだオブジェクトへ。
	{"sync1", "got1"}, {"dbSync", "dbGot"}, {"sync2", "got2"}, {"rsSync1", "rsGot1"}, {"rsSync2", "rsGot2"},
	// sync の中の作成（持ち主の UID）。
	{"got1", "created"}, {"rsGot1", "create.a"}, {"rsGot1", "create.b"}, {"rsGot1", "wrote.a"}, {"rsGot1", "wrote.b"},
	// 作ったオブジェクトから handler へ。
	{"created", "dcRSAdd"}, {"created", "rscRSAdd"}, {"wrote.a", "podAdd.a"}, {"wrote.b", "podAdd.b"},
}

func TestKCMLinesWithBranch(t *testing.T) {
	r := &rec{}
	ix := kcmScenario(r, true)
	links := apply(t, rules(t), r.events)
	checkLinks(t, r, links, nil)
	checkExact(t, r, ix, links, append(slices.Clone(kcmCommon), [][2]string{
		// Add の中の分岐（同じ goroutine の次の行）。
		{"add1", "add1.insert"}, {"add1.insert", "add1.push"},
		{"dbAdd", "dbAdd.insert"}, {"dbAdd.insert", "dbAdd.push"},
		{"add2", "add2.insert"}, {"add3", "add3.insert"}, {"add3.insert", "add3.push"},
		{"add4", "add4.merged"}, {"add5", "add5.insert"}, {"add6", "add6.merged"}, {"add6.merged", "add6.touch"},
		{"addX", "addX.insert"}, {"addX.insert", "addX.push"}, {"add7", "add7.insert"}, {"add7.insert", "add7.push"},
		// 積んだ、または Touch したキーは、次の sync へ。
		{"add1.push", "sync1"}, {"dbAdd.push", "dbSync"}, {"add3.push", "rsSync1"}, {"add6.touch", "rsSync2"}, {"add7.push", "sync3"},
		// 処理中だったキーは、Done の積み直しへ。積み直しから次の sync へ。
		{"add2.insert", "requeue1"}, {"add4.merged", "requeue1"}, {"requeue1", "sync2"},
		{"add5.insert", "requeue2"}, {"requeue2", "rsSync2"},
	}...))
	// workqueue の追加から sync へは直接結ばない（分岐の行を観測しているため）。
	for _, l := range links {
		if l.rule == "workqueue-key" {
			t.Errorf("workqueue-key linked %d -> %d although the branch lines are observed", l.from, l.to)
		}
	}
}

// 分岐の行を観測していない（古い版で行を推測しない、など）ときは、追加から次の sync へ直接結ぶ（0002 の前後関係だけの規則）。
func TestKCMLinesWithoutBranch(t *testing.T) {
	r := &rec{}
	ix := kcmScenario(r, false)
	links := apply(t, rules(t), r.events)
	checkLinks(t, r, links, nil)
	checkExact(t, r, ix, links, append(slices.Clone(kcmCommon), [][2]string{
		{"add1", "sync1"}, {"dbAdd", "dbSync"}, {"add2", "sync2"}, {"add3", "rsSync1"}, {"add4", "sync2"},
		{"add5", "rsSync2"}, {"add6", "rsSync2"}, {"add7", "sync3"},
	}...))
	// まとまりは、取り出しまでの同じキーの追加（sync1 の最中の2つ、rsSync1 の最中の2つ）。
	var wq port.CorrelationRule
	for _, x := range rules(t) {
		if x.Name() == "workqueue-key" {
			wq = x
		}
	}
	var got [][]int
	for _, g := range wq.Merges(r.events) {
		got = append(got, g.Indices)
	}
	want := [][]int{{ix["add2"], ix["add4"]}, {ix["add5"], ix["add6"]}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("Merges = %v, want %v", got, want)
	}
}
