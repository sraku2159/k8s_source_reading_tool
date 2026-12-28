package usecasetest_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/builtin"
	rulefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/correlationrule/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/extracted"
	factfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/factsource/fake"
	identifierbuiltin "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/objectidentifier/builtin"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	filestore "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/file"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const (
	fnWorkqueueAdd   = "k8s.io/client-go/util/workqueue.(*Typed[...]).Add"
	fnSyncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"
	fnLeaseRenew     = "k8s.io/client-go/tools/leaderelection.(*LeaderElector).renew"
)

var (
	kcmProcess = domain.Process{Component: kcm, PID: 100, BinaryPath: "/bin/kube-controller-manager"}

	// kcmProbes は、組み込みの関連付けのルール（workqueue-key）と同じ ID と取り出す値の名前を使う観測する箇所。
	kcmProbes = []domain.Probe{
		{
			ID: builtin.ProbeKCMWorkqueueAdd, Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep,
			Extract: []domain.Extraction{{Name: extracted.Key, Expr: "item"}}, StepKind: "workqueue-add",
		},
		{
			ID: builtin.ProbeKCMDeploymentSync, Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep,
			Extract: []domain.Extraction{{Name: extracted.Key, Expr: "key"}}, StepKind: "controller-sync",
		},
		// どのルールも使わない観測する箇所。ここのイベントは関連付けられなかった処理になる。
		{ID: "kcm-lease-renew", Component: kcm, Function: fnLeaseRenew, Detail: domain.DetailStep, StepKind: "lease-renew"},
	}

	deploymentHeader = domain.TraceHeader{
		Object: domain.SubmittedObject{
			GVK:       domain.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"},
			Namespace: "default", Name: "web", Operation: domain.OperationCreate,
		},
		Source:    domain.ResolvedSource{Commit: commit136},
		StartedAt: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC),
	}
)

func builtinRules(t *testing.T) []port.CorrelationRule {
	t.Helper()
	rules, err := builtin.Rules()
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func newRecorder(t *testing.T, cfg usecase.RecorderConfig) *usecase.Recorder {
	t.Helper()
	r, err := usecase.NewRecorder(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func workqueueAdd(key string) tracerfake.Call {
	return tracerfake.Call{Function: fnWorkqueueAdd, Goroutine: 11, Extracted: map[string]string{extracted.Key: key}}
}

func syncDeployment(key string) tracerfake.Call {
	return tracerfake.Call{
		Function:  fnSyncDeployment,
		Goroutine: 21,
		Stack: []domain.Frame{
			{Function: fnSyncDeployment, File: "pkg/controller/deployment/deployment_controller.go", Line: 580},
			{Function: "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).processNextWorkItem", File: "pkg/controller/deployment/deployment_controller.go", Line: 476},
		},
		Values:    []domain.FrameValues{{Args: []domain.Value{{Name: "key", Type: "string", Text: `"` + key + `"`}}}},
		Extracted: map[string]string{extracted.Key: key},
	}
}

func stepIDs(t *testing.T, tr domain.Trace, kind string) []domain.StepID {
	t.Helper()
	var out []domain.StepID
	for _, s := range tr.Steps {
		if s.Kind == kind {
			out = append(out, s.ID)
		}
	}
	return out
}

// 要件の「フェイクの追跡方式で、同じキーへの workqueue の追加を2回、取り出しを1回起こす」と
// 「追跡の方式をフェイク実装に差し替えて、テストを動かす」。
func TestRecordWorkqueueMerge(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	store := storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
	if err != nil {
		t.Fatal(err)
	}
	// 同じキーの追加を2回、取り出し（sync）を1回。そのあとにもう1回、追加と sync。
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	tracer.Run(kcmProcess, syncDeployment("default/web"))
	tracer.Run(kcmProcess, tracerfake.Call{Function: fnLeaseRenew, Goroutine: 5})
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	tracer.Run(kcmProcess, syncDeployment("default/web"))

	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
	if tr.ID != recording.ID() || tr.Result == nil {
		t.Fatalf("trace %s is not finished (want %s)", tr.ID, recording.ID())
	}
	adds, syncs, leases := stepIDs(t, tr, "workqueue-add"), stepIDs(t, tr, "controller-sync"), stepIDs(t, tr, "lease-renew")
	if len(adds) != 3 || len(syncs) != 2 || len(leases) != 1 || len(tr.Steps) != 6 {
		t.Fatalf("steps = %+v", tr.Steps)
	}

	key := domain.CorrelationKey{Kind: domain.KeyWorkqueueKey, Value: "kube-controller-manager/default/web"}
	// 追加は、直後の sync にだけ結ぶ（3回目の追加より前の追加は、2回目の sync に結ばない）。
	wantLinks := []domain.Link{
		{From: adds[0], To: syncs[0], Rule: "workqueue-key", Basis: []domain.CorrelationKey{key}},
		{From: adds[1], To: syncs[0], Rule: "workqueue-key", Basis: []domain.CorrelationKey{key}},
		{From: adds[2], To: syncs[1], Rule: "workqueue-key", Basis: []domain.CorrelationKey{key}},
	}
	if !reflect.DeepEqual(tr.Result.Links, wantLinks) {
		t.Errorf("links = %+v, want %+v", tr.Result.Links, wantLinks)
	}
	// 2つの追加が1回の処理にまとまったことが、トレースに残る。
	wantMerges := []domain.MergeGroup{{Steps: []domain.StepID{adds[0], adds[1]}, Key: key}}
	if !reflect.DeepEqual(tr.Result.Merges, wantMerges) {
		t.Errorf("merges = %+v, want %+v", tr.Result.Merges, wantMerges)
	}
	if !reflect.DeepEqual(tr.Result.Uncorrelated, leases) {
		t.Errorf("uncorrelated = %v, want %v", tr.Result.Uncorrelated, leases)
	}

	// ステップには、スタック、関連付けのキー、値が入る。
	var sync0 domain.Step
	for _, s := range tr.Steps {
		if s.ID == syncs[0] {
			sync0 = s
		}
	}
	if sync0.Probe != builtin.ProbeKCMDeploymentSync || sync0.Goroutine != 21 || len(sync0.Stack) != 2 ||
		!reflect.DeepEqual(sync0.Keys, []domain.CorrelationKey{key}) {
		t.Errorf("sync step = %+v", sync0)
	}
	values, err := store.LoadValues(ctx, tr.ID, syncs[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(values.Frames) != 1 || values.Frames[0].Args[0].Text != `"default/web"` {
		t.Errorf("sync values = %+v", values)
	}

	// 保存したトレースは、開き直しても同じ内容で読める。
	again, err := store.Reopen().Get(ctx, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, tr) {
		t.Errorf("reopened trace differs:\n got %+v\nwant %+v", again, tr)
	}
	// 2回目の Stop は同じ結果を返す。
	if tr2, err := recording.Stop(ctx); err != nil || !reflect.DeepEqual(tr2, tr) {
		t.Errorf("second Stop = (%+v, %v)", tr2, err)
	}
}

// 記録の途中でも、届いたステップを保存先から読める（リアルタイムの表示の元）。
func TestRecordAppendsStepsWhileRecording(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	store := storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	tracer.Run(kcmProcess, syncDeployment("default/web"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		tr, err := store.Get(ctx, recording.ID())
		if err != nil {
			t.Fatal(err)
		}
		if tr.Result != nil {
			t.Fatal("trace is finished before Stop")
		}
		if len(tr.Steps) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("got %d steps while recording, want 2", len(tr.Steps))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := recording.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

// gatedStore は、gate が閉じるまで AppendStep を待たせる保存先。記録の読み手を遅らせて、追跡の方式にイベントを
// 捨てさせるのに使う。
type gatedStore struct {
	*storefake.Store
	gate <-chan struct{}
}

func (s gatedStore) AppendStep(ctx context.Context, id domain.TraceID, step domain.Step, values domain.StepValues) error {
	<-s.gate
	return s.Store.AppendStep(ctx, id, step, values)
}

// 追跡の方式が捨てたイベントは、黙って捨てずに、その位置にトレースの捨てた数の通知（Trace.Losses）として残る
// （#80 の決め、docs/decisions/0032-lost-events-sum-type.md）。観測ではないので、関連付けのルールには型の上で届かず
// （domain.Observation はイベントとアクセスだけを持つ）、関連付けられなかった処理にも入れない。
func TestRecordKeepsLostEvents(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	gate := make(chan struct{})
	store := gatedStore{Store: storefake.New(), gate: gate}
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	// 保存を止めているあいだに、追跡の方式が溜められる数より多く起こす。キーは1件ずつ変える
	// （同じキーのイベントの組はすべて Link で判定するので、同じキーを数千件にするとテストが遅くなる）。
	const n = 4096 + 200
	for i := range n {
		tracer.Run(kcmProcess, workqueueAdd("default/web-"+strconv.Itoa(i)))
	}
	close(gate)
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(tr.Losses) == 0 {
		t.Fatal("no lost events were recorded")
	}
	dropped := 0
	for _, l := range tr.Losses {
		dropped += l.Lost.Count
		if l.Lost.Component != kcm {
			t.Errorf("lost events = %+v, want component %s", l, kcm)
		}
		if slices.Contains(tr.Result.Uncorrelated, l.ID) {
			t.Errorf("lost events %s are in the uncorrelated list", l.ID)
		}
	}
	if len(tr.Steps)+dropped != n {
		t.Errorf("observed %d + dropped %d != %d", len(tr.Steps), dropped, n)
	}
}

// 前後を表すルールでも、コンポーネントをまたぐ関連付けは絞らない（1つの書き込みが複数の受信を起こす）。
// 前後を表さないルールの関連付けは、同じコンポーネントの中でもすべて残す。
func TestRecordNarrowsOnlyOrderedLinksInOneComponent(t *testing.T) {
	ctx := context.Background()
	apiserver := domain.Process{Component: "kube-apiserver", PID: 200}
	etcdProc := domain.Process{Component: etcd, PID: 300}
	probes := []domain.Probe{
		{ID: "put", Component: etcd, Function: "put", Detail: domain.DetailStep, StepKind: "etcd-put", Extract: []domain.Extraction{{Name: "k", Expr: "k"}}},
		{ID: "notify", Component: etcd, Function: "notify", Detail: domain.DetailStep, StepKind: "etcd-notify", Extract: []domain.Extraction{{Name: "k", Expr: "k"}}},
		{ID: "recv", Component: apiserver.Component, Function: "recv", Detail: domain.DetailStep, StepKind: "apiserver-recv", Extract: []domain.Extraction{{Name: "k", Expr: "k"}}},
	}
	call := func(fn string) tracerfake.Call {
		return tracerfake.Call{Function: fn, Goroutine: 1, Extracted: map[string]string{"k": "/registry/a@5"}}
	}
	for _, ordered := range []bool{true, false} {
		t.Run(map[bool]string{true: "Ordered", false: "Unordered"}[ordered], func(t *testing.T) {
			tracer := tracerfake.New(apiserver, etcdProc)
			rule := rulefake.Rule{RuleName: "key", Kind: "etcd-key-revision", Field: "k", InOrder: ordered}
			rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(probes...), Rules: []port.CorrelationRule{rule}, Store: storefake.New()})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: apiserver}, {Process: etcdProc}})
			if err != nil {
				t.Fatal(err)
			}
			tracer.Run(etcdProc, call("put"))
			tracer.Run(etcdProc, call("notify"))
			tracer.Run(etcdProc, call("notify"))
			tracer.Run(apiserver, call("recv"))
			tracer.Run(apiserver, call("recv"))
			tr, err := recording.Stop(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := tr.Validate(); err != nil {
				t.Fatal(err)
			}
			kinds := map[domain.StepID]string{}
			for _, s := range tr.Steps {
				kinds[s.ID] = s.Kind
			}
			count := map[string]int{}
			for _, l := range tr.Result.Links {
				count[kinds[l.From]+">"+kinds[l.To]]++
			}
			// put から notify へは、前後を表すルールなら直後の1件、そうでなければ2件。
			// コンポーネントをまたぐ notify から recv へは、どちらでも 2×2 件。
			wantPutNotify := map[bool]int{true: 1, false: 2}[ordered]
			if count["etcd-put>etcd-notify"] != wantPutNotify || count["etcd-notify>apiserver-recv"] != 4 || count["etcd-put>apiserver-recv"] != 2 {
				t.Errorf("links by kinds = %v", count)
			}
		})
	}
}

// selectLiar は、Select で候補にない組と、根拠を書き換えた組を返す。
type selectLiar struct{ port.CorrelationRule }

func (w selectLiar) Select(_ []domain.Observation, links []domain.ObservationLink) []domain.ObservationLink {
	out := []domain.ObservationLink{{From: 1, To: 0, Basis: []domain.CorrelationKey{{Kind: "x", Value: "made-up"}}}}
	for _, l := range links {
		out = append(out, domain.ObservationLink{From: l.From, To: l.To, Basis: []domain.CorrelationKey{{Kind: "x", Value: "changed"}}}, l)
	}
	return out
}

// Select が候補にない組を返しても、記録は候補のとおりの関連付けだけを使い、根拠も候補のものにする。
func TestRecordUsesOnlyCandidatesFromSelect(t *testing.T) {
	ctx := context.Background()
	proc := domain.Process{Component: etcd, PID: 300}
	probes := []domain.Probe{
		{ID: "put", Component: etcd, Function: "put", Detail: domain.DetailStep, StepKind: "etcd-put", Extract: []domain.Extraction{{Name: "k", Expr: "k"}}},
		{ID: "notify", Component: etcd, Function: "notify", Detail: domain.DetailStep, StepKind: "etcd-notify", Extract: []domain.Extraction{{Name: "k", Expr: "k"}}},
	}
	tracer := tracerfake.New(proc)
	rule := selectLiar{rulefake.Rule{RuleName: "key", Kind: "etcd-key-revision", Field: "k", InOrder: true}}
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(probes...), Rules: []port.CorrelationRule{rule}, Store: storefake.New()})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: proc}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(proc, tracerfake.Call{Function: "put", Goroutine: 1, Extracted: map[string]string{"k": "/a@5"}})
	tracer.Run(proc, tracerfake.Call{Function: "notify", Goroutine: 2, Extracted: map[string]string{"k": "/a@5"}})
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.CorrelationKey{{Kind: "etcd-key-revision", Value: "/a@5"}}
	if len(tr.Result.Links) != 1 || tr.Result.Links[0].From != tr.Steps[0].ID || tr.Result.Links[0].To != tr.Steps[1].ID || !slices.Equal(tr.Result.Links[0].Basis, want) {
		t.Errorf("links = %+v, want only %s -> %s with basis %v", tr.Result.Links, tr.Steps[0].ID, tr.Steps[1].ID, want)
	}
}

func TestRecorderErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := usecase.NewRecorder(usecase.RecorderConfig{}); err == nil {
		t.Error("NewRecorder without inputs succeeded")
	}
	if _, err := usecase.NewRecorder(usecase.RecorderConfig{
		Tracer: tracerfake.New(), Probes: probefake.New(), Store: storefake.New(), Rules: []port.CorrelationRule{nil},
	}); err == nil {
		t.Error("NewRecorder with a nil rule succeeded")
	}

	store := storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracerfake.New(kcmProcess), Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
	})
	// 観測する箇所の定義がどのプロセスにもない。
	if _, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: domain.Process{Component: etcd, PID: 1}}}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Start without probes = %v, want ErrInvalidArgument", err)
	}
	// アタッチできないプロセスがあれば、トレースを作らない。
	missing := domain.Process{Component: kcm, PID: 999}
	if _, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}, {Process: missing}}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Start with a missing process = %v, want ErrNotFound", err)
	}
	if list, err := store.List(ctx, domain.TraceFilter{}); err != nil || len(list) != 0 {
		t.Errorf("traces after failed Start = (%v, %v), want none", list, err)
	}
}

// failingStore は、AppendStep に失敗する保存先。
type failingStore struct {
	*storefake.Store
	mu    sync.Mutex
	calls int
}

func (s *failingStore) AppendStep(context.Context, domain.TraceID, domain.Step, domain.StepValues) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return errors.New("disk full")
}

// ステップを保存できなかったら、エラーを返し、トレースは、取りこぼしを隠さないよう、途中で終わったものとして完了する。
func TestRecordFinishesAsInterruptedWhenAppendFails(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	store := &failingStore{Store: storefake.New()}
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	if err != nil {
		t.Fatal(err)
	}
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	if _, err := recording.Stop(ctx); err == nil {
		t.Fatal("Stop succeeded although steps were not stored")
	}
	tr, err := store.Get(ctx, recording.ID())
	if err != nil {
		t.Fatal(err)
	}
	if tr.Result == nil || !tr.Result.Interrupted {
		t.Errorf("result = %+v, want an interrupted one", tr.Result)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.calls != 1 {
		t.Errorf("AppendStep was called %d times after the first failure, want 1 in total", store.calls)
	}
}

// 読めなかった値は、フラグと理由ごとトレースに残る（判断の記録 0007、要件「値を読めなかったときは、読めなかったことと
// 理由を表示します」）。フェイクの追跡方式で流し、ファイルの保存先に保存して、開き直して読む。
func TestRecordKeepsUnreadableValues(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := filestore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	tracer := tracerfake.New(kcmProcess)
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
	if err != nil {
		t.Fatal(err)
	}
	call := syncDeployment("default/web")
	unreadable := domain.Value{Name: "dc", Type: "*deployment.DeploymentController", Unreadable: "no location in the debug information"}
	call.Values = []domain.FrameValues{{Args: []domain.Value{call.Values[0].Args[0], unreadable}}}
	tracer.Run(kcmProcess, call)
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	syncs := stepIDs(t, tr, "controller-sync")
	if len(syncs) != 1 {
		t.Fatalf("steps = %+v", tr.Steps)
	}

	reopened, err := filestore.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	values, err := reopened.LoadValues(ctx, tr.ID, syncs[0])
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(values.Frames, call.Values) {
		t.Errorf("values = %+v, want %+v", values.Frames, call.Values)
	}
}

// TestRecordNarrowsToSubmittedData は、要件の「送信中に起きるリースの更新などの処理を確認する」行と
// 「観測する箇所を1つ外して、Deployment を送信する」行を、0016 の決まりで確かめる。関係しないステップ
// （リースの更新、別の Deployment の処理）は保存したまま Unrelated に記し、起点からたどれない関係するステップは
// 「関連付けられなかった処理」に残す。
func TestRecordNarrowsToSubmittedData(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name             string
		probes           []domain.Probe
		wantUncorrelated []string // ステップの種類
		wantUnrelated    []string
		wantSteps        int
	}{
		{"all probes", kcmProbes, nil, []string{"lease-renew", "workqueue-add", "controller-sync"}, 5},
		// workqueue の追加の観測を外すと、web の sync は起点（自分自身が web を指す）として残り、ほかとはつながらない。
		{"without workqueue add", kcmProbes[1:], []string{"controller-sync"}, []string{"lease-renew", "controller-sync"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracer := tracerfake.New(kcmProcess)
			store := storefake.New()
			rec := newRecorder(t, usecase.RecorderConfig{
				Tracer: tracer, Probes: probefake.New(tc.probes...), Rules: builtinRules(t), Store: store, Objects: identifierbuiltin.Identifier{},
			})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
			if err != nil {
				t.Fatal(err)
			}
			tracer.Run(kcmProcess, workqueueAdd("default/web"))
			tracer.Run(kcmProcess, tracerfake.Call{Function: fnLeaseRenew, Goroutine: 5})
			tracer.Run(kcmProcess, syncDeployment("default/web"))
			tracer.Run(kcmProcess, workqueueAdd("default/other"))
			tracer.Run(kcmProcess, syncDeployment("default/other"))

			tr, err := recording.Stop(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := tr.Validate(); err != nil {
				t.Fatal(err)
			}
			kinds := map[domain.StepID]string{}
			for _, s := range tr.Steps {
				kinds[s.ID] = s.Kind
			}
			kindsOf := func(ids []domain.StepID) []string {
				var out []string
				for _, id := range ids {
					out = append(out, kinds[id])
				}
				return out
			}
			if got := kindsOf(tr.Result.Uncorrelated); !slices.Equal(got, tc.wantUncorrelated) {
				t.Errorf("uncorrelated = %v, want %v", got, tc.wantUncorrelated)
			}
			if got := kindsOf(tr.Result.Unrelated); !slices.Equal(got, tc.wantUnrelated) {
				t.Errorf("unrelated = %v, want %v", got, tc.wantUnrelated)
			}
			// 関係しないステップも消さずに保存する（0016 の扱い1）。
			if len(tr.Steps) != tc.wantSteps {
				t.Errorf("stored %d steps, want %d", len(tr.Steps), tc.wantSteps)
			}
		})
	}
}

// TestRecordNarrowsFromFirstCreatedObject は、送信したオブジェクトが分からない記録（kubectl で送った記録、#624）を、
// 記録の中で最初に作られたオブジェクトを起点に絞ることを確かめる（0016）。作成の前のリースの更新と、作成でも
// Event の作成は起点にしない。
func TestRecordNarrowsFromFirstCreatedObject(t *testing.T) {
	ctx := context.Background()
	const fnOptimisticPut = "go.etcd.io/etcd/client/v3/kubernetes.Client.OptimisticPut"
	write := domain.Probe{
		ID: builtin.ProbeAPIServerEtcdWrite, Component: kcm, Function: fnOptimisticPut, Return: true, Detail: domain.DetailStep,
		Extract: []domain.Extraction{
			{Name: extracted.Key, Expr: "key"}, {Name: extracted.Succeeded, Expr: "resp.Succeeded"},
			{Name: extracted.ExpectedRevision, Expr: "expectedRevision"},
		},
		StepKind: "etcd-write",
	}
	put := func(key, expected string) tracerfake.Call {
		return tracerfake.Call{Function: fnOptimisticPut, Goroutine: 31, Extracted: map[string]string{
			extracted.Key: key, extracted.Succeeded: "true", extracted.ExpectedRevision: expected,
		}}
	}
	header := deploymentHeader
	header.Object = domain.SubmittedObject{}
	created := []tracerfake.Call{
		{Function: fnLeaseRenew, Goroutine: 5},
		put("/registry/events/default/other.17f3a", "0"),
		put("/registry/deployments/default/web", "0"),
		workqueueAdd("default/web"),
		syncDeployment("default/web"),
		put("/registry/deployments/default/other", "0"),
		workqueueAdd("default/other"),
		syncDeployment("default/other"),
	}
	for _, tc := range []struct {
		name          string
		startup       []domain.ComponentName
		calls         []tracerfake.Call
		wantUnrelated []string // ステップの種類
	}{
		{
			"first created object",
			nil,
			created,
			[]string{"lease-renew", "etcd-write", "etcd-write", "workqueue-add", "controller-sync"},
		},
		{
			// 起動の記録では、起動の途中に作られたオブジェクトを起点にすると、起動の処理がほとんど隠れる。
			"a recording of the start narrows nothing",
			[]domain.ComponentName{kcm},
			created,
			nil,
		},
		{
			"no creation narrows nothing",
			nil,
			[]tracerfake.Call{
				{Function: fnLeaseRenew, Goroutine: 5},
				put("/registry/deployments/default/web", "41"),
				workqueueAdd("default/web"),
			},
			nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracer := tracerfake.New(kcmProcess)
			rec := newRecorder(t, usecase.RecorderConfig{
				Tracer: tracer, Probes: probefake.New(append(slices.Clone(kcmProbes), write)...), Rules: builtinRules(t),
				Store: storefake.New(), Objects: identifierbuiltin.Identifier{},
			})
			header := header
			header.Startup = tc.startup
			recording, err := rec.Start(ctx, header, []usecase.Target{{Process: kcmProcess, Source: header.Source}})
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range tc.calls {
				tracer.Run(kcmProcess, c)
			}
			tr, err := recording.Stop(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := tr.Validate(); err != nil {
				t.Fatal(err)
			}
			kinds := map[domain.StepID]string{}
			for _, s := range tr.Steps {
				kinds[s.ID] = s.Kind
			}
			var got []string
			for _, id := range tr.Result.Unrelated {
				got = append(got, kinds[id])
			}
			if !slices.Equal(got, tc.wantUnrelated) {
				t.Errorf("unrelated = %v, want %v", got, tc.wantUnrelated)
			}
		})
	}
}

// 記録は、ステップを保存するたびに UI に配信する（trace-step と current-position の順）。配信に失敗しても
// 記録は続け、ステップは保存先に残る。
func TestRecordPublishesSteps(t *testing.T) {
	cases := []struct {
		name   string
		events port.EventPublisher
	}{
		{name: "publishes", events: publisherfake.New()},
		{name: "publish fails", events: failingPublisher{errors.New("publish failed")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := t.Context()
			tracer := tracerfake.New(kcmProcess)
			store := storefake.New()
			rec := newRecorder(t, usecase.RecorderConfig{
				Tracer: tracer, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: store,
				Events: c.events,
			})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
			if err != nil {
				t.Fatal(err)
			}
			tracer.Run(kcmProcess, workqueueAdd("default/web"))
			tracer.Run(kcmProcess, syncDeployment("default/web"))
			tr, err := recording.Stop(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(tr.Steps) != 2 {
				t.Fatalf("got %d steps, want 2", len(tr.Steps))
			}
			p, ok := c.events.(*publisherfake.Publisher)
			if !ok {
				return
			}
			var got []string
			for _, e := range p.Events() {
				var data struct {
					TraceID domain.TraceID `json:"traceId"`
					StepID  domain.StepID  `json:"stepId"`
					Step    struct {
						ID domain.StepID `json:"id"`
					} `json:"step"`
				}
				if err := json.Unmarshal(e.Data, &data); err != nil {
					t.Fatal(err)
				}
				if data.TraceID != recording.ID() {
					t.Errorf("event %s trace = %q, want %q", e.Kind, data.TraceID, recording.ID())
				}
				got = append(got, string(e.Kind)+" "+string(cmp.Or(data.StepID, data.Step.ID)))
			}
			want := []string{"trace-step s1", "current-position s1", "trace-step s2", "current-position s2"}
			if !slices.Equal(got, want) {
				t.Errorf("events = %v, want %v", got, want)
			}
		})
	}
}

// TestRecordAttachErrors は、記録の途中のアタッチに失敗しても記録を続け、記録を終えたあとはアタッチせずに
// domain.ErrTraceFinished を返すことを確かめる。
func TestRecordAttachErrors(t *testing.T) {
	ctx := testContext(t)
	rejected := domain.Process{Component: kcm, PID: 102, BinaryPath: kcmProcess.BinaryPath}
	fake := tracerfake.New(kcmProcess, rejected)
	refusing := &refusingTracer{Tracer: fake, refused: map[int]bool{}, detach: map[int]bool{}}
	r := newRecorder(t, usecase.RecorderConfig{Tracer: refusing, Probes: probefake.New(kcmProbes...), Rules: builtinRules(t), Store: storefake.New()})
	rec, err := r.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
	if err != nil {
		t.Fatal(err)
	}
	unknown := domain.Process{Component: kcm, PID: 999, BinaryPath: kcmProcess.BinaryPath}
	if err := rec.Attach(ctx, usecase.Target{Process: unknown, Source: deploymentHeader.Source}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Attach to an unknown process = %v, want ErrNotFound", err)
	}
	// 観測する箇所の定義がないコンポーネントにはアタッチしない。
	other := domain.Process{Component: "no-probes", PID: 5}
	if err := rec.Attach(ctx, usecase.Target{Process: other, Source: deploymentHeader.Source}); err != nil {
		t.Errorf("Attach to a component without probes = %v, want nil", err)
	}
	// 観測する箇所の設定に失敗したら、アタッチしたものを外す。記録は続ける。
	refusing.refuse(rejected.PID)
	if err := rec.Attach(ctx, usecase.Target{Process: rejected, Source: deploymentHeader.Source}); err == nil {
		t.Error("Attach whose SetProbes fails = nil, want an error")
	}
	if !refusing.detached(rejected.PID) {
		t.Error("the session whose SetProbes failed was not detached")
	}
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	tr, err := rec.Stop(ctx)
	if err != nil || len(tr.Steps) != 1 {
		t.Fatalf("Stop = %d steps, %v, want 1 step", len(tr.Steps), err)
	}
	if err := rec.Attach(ctx, usecase.Target{Process: kcmProcess, Source: deploymentHeader.Source}); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("Attach after Stop = %v, want ErrTraceFinished", err)
	}
	if err := rec.MarkRestart(ctx, domain.RestartMark{Component: kcm}); !errors.Is(err, domain.ErrTraceFinished) {
		t.Errorf("MarkRestart after Stop = %v, want ErrTraceFinished", err)
	}
}

// refusingTracer は、refuse で指定したプロセスのセッションの SetProbes を失敗させ、外したかを記録する。
type refusingTracer struct {
	port.Tracer
	mu      sync.Mutex
	refused map[int]bool
	detach  map[int]bool
}

func (r *refusingTracer) refuse(pid int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refused[pid] = true
}

func (r *refusingTracer) detached(pid int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.detach[pid]
}

func (r *refusingTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	s, err := r.Tracer.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.refused[p.PID] {
		return s, nil
	}
	return refusingSession{TraceSession: s, pid: p.PID, t: r}, nil
}

type refusingSession struct {
	port.TraceSession
	pid int
	t   *refusingTracer
}

func (s refusingSession) SetProbes(context.Context, []domain.Probe) ([]domain.RejectedProbe, error) {
	return nil, errors.New("probes refused")
}

func (s refusingSession) Detach(ctx context.Context) error {
	s.t.mu.Lock()
	s.t.detach[s.pid] = true
	s.t.mu.Unlock()
	return s.TraceSession.Detach(ctx)
}

// 記録を始めたときに参照先のソースに置けなかった定義は、トレースの頭にコンポーネントごとに残す（#786）。置けなかった
// 定義のないコンポーネントは入れず、渡した頭は変えない。
func TestRecordKeepsUnplacedProbesInHeader(t *testing.T) {
	ctx := context.Background()
	tracer := tracerfake.New(kcmProcess)
	store := storefake.New()
	gone := domain.UnplacedProbe{
		Probe: domain.Probe{ID: "kcm-consistency-wrote-at", Component: kcm, Function: "k8s.io/kubernetes/pkg/controller/util/consistency.(*RealConsistencyStore).WroteAt", StepKind: "wrote-at"},
		Point: domain.ProbeEntry, Reason: domain.UnplacedFunctionMissing,
	}
	other := domain.UnplacedProbe{
		Probe: domain.Probe{ID: "scheduler-assume", Component: "kube-scheduler", Function: "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume", StepKind: "assume"},
		Point: domain.ProbeEntry, Reason: domain.UnplacedVariableMissing, Variables: []string{"assumedPodInfo"},
	}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: tracer, Probes: probefake.New(kcmProbes...).WithUnplaced(gone, other), Rules: builtinRules(t), Store: store,
	})
	header := deploymentHeader
	recording, err := rec.Start(ctx, header, []usecase.Target{{Process: kcmProcess, Source: header.Source}})
	if err != nil {
		t.Fatal(err)
	}
	tr, err := recording.Stop(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[domain.ComponentName][]domain.UnplacedProbe{kcm: {gone}}
	if !reflect.DeepEqual(tr.Header.Unplaced, want) {
		t.Errorf("header unplaced = %+v, want %+v", tr.Header.Unplaced, want)
	}
	if header.Unplaced != nil {
		t.Errorf("Start changed the header it was given: %+v", header.Unplaced)
	}
}

// ビルドに使った Go が古く、runtime.g に項目がないときは、その値だけを取り出さずに記録を始め、理由をトレースの見出しに残す。
// 条件がその項目を読む定義は、観測しない定義として残す。バイナリに項目があれば、定義のまま記録する。
func TestRecordWithoutTheGoroutineFieldOfTheBinary(t *testing.T) {
	const parentGoid = domain.FactKey("dwarf-field:runtime.g#parentGoid")
	key := domain.Extraction{Name: extracted.Key, Expr: "key"}
	parent := domain.Extraction{Name: "parentGoroutine", Expr: "runtime.curg.parentGoid"}
	sync := domain.Probe{ID: "sync", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "controller-sync", Extract: []domain.Extraction{key, parent}}
	child := domain.Probe{ID: "child", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "child", Condition: "runtime.curg.parentGoid == 1"}
	for _, tc := range []struct {
		name         string
		prepare      func(*factfake.Source)
		wantProbes   []domain.Probe
		wantMissing  map[domain.ComponentName][]domain.MissingValue
		wantUnplaced map[domain.ComponentName][]domain.UnplacedProbe
	}{
		{name: "the field exists", prepare: func(f *factfake.Source) { f.Set(kcm, parentGoid, "uint64") }, wantProbes: []domain.Probe{sync, child}},
		{name: "not known", prepare: func(f *factfake.Source) { f.Fail(errors.New("no DWARF")) }, wantProbes: []domain.Probe{sync, child}},
		{
			name: "no such field", prepare: func(*factfake.Source) {},
			wantProbes:   []domain.Probe{{ID: "sync", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "controller-sync", Extract: []domain.Extraction{key}}},
			wantMissing:  map[domain.ComponentName][]domain.MissingValue{kcm: {{Probe: "sync", Name: parent.Name, Expr: parent.Expr, Fact: parentGoid}}},
			wantUnplaced: map[domain.ComponentName][]domain.UnplacedProbe{kcm: {{Probe: child, Point: domain.ProbeEntry, Reason: domain.UnplacedVariableMissing, Variables: []string{parent.Expr}}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			facts := factfake.New(domain.FactDWARFField)
			tc.prepare(facts)
			collector, err := usecase.NewFactCollector(facts)
			mustDo(t, err)
			tracer := &probesTracer{Tracer: tracerfake.New(kcmProcess)}
			rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(sync, child), Store: storefake.New(), Facts: collector})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}})
			mustDo(t, err)
			tr, err := recording.Stop(ctx)
			mustDo(t, err)
			if !reflect.DeepEqual(tracer.set, tc.wantProbes) {
				t.Errorf("SetProbes got %+v, want %+v", tracer.set, tc.wantProbes)
			}
			if !reflect.DeepEqual(tr.Header.MissingValues, tc.wantMissing) {
				t.Errorf("missing values = %+v, want %+v", tr.Header.MissingValues, tc.wantMissing)
			}
			if !reflect.DeepEqual(tr.Header.Unplaced, tc.wantUnplaced) {
				t.Errorf("unplaced = %+v, want %+v", tr.Header.Unplaced, tc.wantUnplaced)
			}
		})
	}
}

// 記録の途中に足した定義の値が、読む項目がバイナリにないので外れるときは、残りを反映したうえで1回だけ知らせる。記録を
// 始めたときに見出しに残したものは、知らせ直さない。
func TestReloadTellsNewlyMissingValues(t *testing.T) {
	ctx := testContext(t)
	parent := []domain.Extraction{{Name: "parent", Expr: "runtime.curg.parentGoid"}}
	first := domain.Probe{ID: "first", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "a", Extract: parent}
	added := domain.Probe{ID: "added", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "b", Extract: parent}
	facts, err := usecase.NewFactCollector(factfake.New(domain.FactDWARFField))
	mustDo(t, err)
	overrides := usecase.NewProbeOverrides(probefake.New(first))
	tracer := &probesTracer{Tracer: tracerfake.New(kcmProcess)}
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: overrides, Store: storefake.New(), Facts: facts})
	targets := []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}}
	recording, err := rec.Start(ctx, deploymentHeader, targets)
	mustDo(t, err)
	if err := recording.Reload(ctx, targets); err != nil {
		t.Errorf("Reload without changes = %v, want nil", err)
	}
	mustDo(t, overrides.Set(ctx, added, deploymentHeader.Source))
	if err := recording.Reload(ctx, targets); !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), `"added"`) || strings.Contains(err.Error(), `"first"`) {
		t.Errorf("Reload after adding a probe = %v, want ErrInvalidArgument that names only the added probe", err)
	}
	if len(tracer.set) != 2 || tracer.set[1].ID != added.ID || len(tracer.set[1].Extract) != 0 {
		t.Errorf("SetProbes got %+v, want both probes without the missing value", tracer.set)
	}
	if err := recording.Reload(ctx, targets); err != nil {
		t.Errorf("second Reload = %v, want nil", err)
	}
	_, err = recording.Stop(ctx)
	mustDo(t, err)
}

// 追跡の方式が断った定義（式のエラーなど）があっても、それだけを外して記録を始め、理由をトレースの見出しに残す。
func TestRecordSkipsProbesTheTracerRejects(t *testing.T) {
	ctx := testContext(t)
	good := domain.Probe{ID: "good", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "good"}
	broken := domain.Probe{ID: "broken", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "broken"}
	tracer := tracerfake.New(kcmProcess)
	tracer.Reject(broken.ID, "no variable kye")
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(broken, good), Store: storefake.New()})
	targets := []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}}
	recording, err := rec.Start(ctx, deploymentHeader, targets)
	mustDo(t, err)
	tracer.Run(kcmProcess, syncDeployment("default/web"))
	tracer.Run(kcmProcess, workqueueAdd("default/web"))
	// 見出しに残したものは、知らせ直さず、完了したときの分にも入れない。
	mustDo(t, recording.Reload(ctx, targets))
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	if len(tr.Steps) != 1 || tr.Steps[0].Probe != good.ID {
		t.Errorf("steps = %+v, want one step of %q", tr.Steps, good.ID)
	}
	want := map[domain.ComponentName][]domain.UnplacedProbe{kcm: {{Probe: broken, Point: domain.ProbeEntry, Reason: domain.UnplacedRejected, Detail: "no variable kye"}}}
	if !reflect.DeepEqual(tr.Header.Unplaced, want) {
		t.Errorf("header unplaced = %+v, want %+v", tr.Header.Unplaced, want)
	}
	if tr.Result.Unplaced != nil {
		t.Errorf("result unplaced = %+v, want nil", tr.Result.Unplaced)
	}
}

// どの定義も断られたら、何も観測しない記録は始めず、理由を返してデタッチする。起動の記録は、続くコンポーネントで観測できる
// ことがあるので始める。
func TestRecordWithOnlyRejectedProbes(t *testing.T) {
	ctx := testContext(t)
	broken := domain.Probe{ID: "broken", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "broken"}
	fake := tracerfake.New(kcmProcess)
	fake.Reject(broken.ID, "no variable kye: "+domain.ErrInvalidArgument.Error())
	tracer := &probesTracer{Tracer: fake}
	store := storefake.New()
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: probefake.New(broken), Store: store})
	targets := []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}}
	if _, err := rec.Start(ctx, deploymentHeader, targets); !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), "no variable kye") {
		t.Errorf("Start = %v, want ErrInvalidArgument with the reason", err)
	} else if n := strings.Count(err.Error(), domain.ErrInvalidArgument.Error()); n != 1 {
		t.Errorf("Start = %q, want %q once, got %d", err, domain.ErrInvalidArgument, n)
	}
	if tracer.detached != 1 {
		t.Errorf("detached %d sessions, want 1", tracer.detached)
	}
	if list, err := store.List(ctx, domain.TraceFilter{}); err != nil || len(list) != 0 {
		t.Errorf("traces = %+v, %v, want none", list, err)
	}
	recording, err := rec.Start(ctx, domain.TraceHeader{Source: deploymentHeader.Source, Startup: []domain.ComponentName{kcm}}, targets)
	mustDo(t, err)
	_, err = recording.Stop(ctx)
	mustDo(t, err)
}

// 記録を始めたあとにアタッチしたプロセスと、途中で替えた定義で断られたものは、完了したトレースに残す。替えた人には
// Reload のエラーで知らせ、直したら残さない。
func TestRecordKeepsProbesRejectedAfterTheStart(t *testing.T) {
	ctx := testContext(t)
	restarted := domain.Process{Component: kcm, PID: kcmProcess.PID + 1}
	first := domain.Probe{ID: "first", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "first"}
	fixed := domain.Probe{ID: "fixed", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "fixed"}
	broken := domain.Probe{ID: "broken", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "broken"}
	tracer := tracerfake.New(kcmProcess, restarted)
	// 追跡の方式の理由は、domain.ErrInvalidArgument の文で終わることがある。まとめた文では、同じ言葉を重ねない。
	tracer.Reject(fixed.ID, "no variable a: "+domain.ErrInvalidArgument.Error())
	tracer.Reject(broken.ID, "no variable b")
	overrides := usecase.NewProbeOverrides(probefake.New(first))
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: overrides, Store: storefake.New()})
	target := usecase.Target{Process: kcmProcess, Source: deploymentHeader.Source}
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{target})
	mustDo(t, err)
	mustDo(t, overrides.Set(ctx, fixed, deploymentHeader.Source))
	var notObserved *usecase.NotObservedError
	if err := recording.Reload(ctx, []usecase.Target{target}); !errors.Is(err, domain.ErrInvalidArgument) || !strings.Contains(err.Error(), "no variable a") {
		t.Errorf("Reload after adding a rejected probe = %v, want ErrInvalidArgument with the reason", err)
	} else if n := strings.Count(err.Error(), domain.ErrInvalidArgument.Error()); n != 1 {
		t.Errorf("Reload = %q, want %q once, got %d", err, domain.ErrInvalidArgument, n)
	} else if !errors.As(err, &notObserved) || len(notObserved.Unplaced) != 1 || notObserved.Unplaced[0].Probe.ID != fixed.ID || notObserved.Other != nil {
		t.Errorf("Reload after adding a rejected probe = %#v, want a NotObservedError with only %q", err, fixed.ID)
	}
	mustDo(t, overrides.Remove(ctx, kcm, fixed.ID, deploymentHeader.Source))
	mustDo(t, overrides.Set(ctx, broken, deploymentHeader.Source))
	mustDo(t, recording.Attach(ctx, usecase.Target{Process: restarted, Source: deploymentHeader.Source}))
	tracer.Run(restarted, syncDeployment("default/web"))
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	if len(tr.Steps) != 1 || tr.Steps[0].Probe != first.ID {
		t.Errorf("steps = %+v, want one step of %q", tr.Steps, first.ID)
	}
	if tr.Header.Unplaced != nil {
		t.Errorf("header unplaced = %+v, want nil", tr.Header.Unplaced)
	}
	us := tr.Result.Unplaced[kcm]
	if len(tr.Result.Unplaced) != 1 || len(us) != 2 {
		t.Fatalf("result unplaced = %+v, want %q and %q", tr.Result.Unplaced, fixed.ID, broken.ID)
	}
	if u := us[0]; u.Probe.ID != fixed.ID || u.Since.IsZero() || u.Until.IsZero() || !u.Removed {
		t.Errorf("unplaced[0] = %+v, want %q removed during the recording", u, fixed.ID)
	}
	if u := us[1]; u.Probe.ID != broken.ID || u.Reason != domain.UnplacedRejected || u.Detail != "no variable b" || u.Since.IsZero() || !u.Until.IsZero() {
		t.Errorf("unplaced[1] = %+v, want %q rejected until the end", u, broken.ID)
	}
}

// 記録の途中に間違えて足した定義を直すと、その後の処理を記録し、いつから観測したかを完了したトレースに残す。
func TestRecordTellsWhenAFixedProbeStartsToBeObserved(t *testing.T) {
	ctx := testContext(t)
	first := domain.Probe{ID: "first", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "first"}
	mine := domain.Probe{ID: "mine", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "mine"}
	wrong := mine
	wrong.Condition = `kye == "default/web"`
	overrides := usecase.NewProbeOverrides(probefake.New(first))
	fake := tracerfake.New(kcmProcess)
	tracer := unknownVariableTracer{Tracer: fake, condition: wrong.Condition, name: "kye"}
	start := deploymentHeader.StartedAt
	var ticks atomic.Int64
	now := func() time.Time { return start.Add(time.Duration(ticks.Add(1)) * time.Second) }
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: overrides, Store: storefake.New(), Now: now})
	targets := []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}}
	recording, err := rec.Start(ctx, deploymentHeader, targets)
	mustDo(t, err)
	mustDo(t, overrides.Set(ctx, wrong, deploymentHeader.Source))
	var notObserved *usecase.NotObservedError
	if err := recording.Reload(ctx, targets); !errors.As(err, &notObserved) || notObserved.Unplaced[0].Cause != domain.RejectVariableMissing || !slices.Equal(notObserved.Unplaced[0].Variables, []string{"kye"}) {
		t.Errorf("Reload with a wrong condition = %#v, want a NotObservedError with the cause %s of kye", err, domain.RejectVariableMissing)
	}
	// エラーを残したまま別の項目だけを直したときも、まだ観測していないことを知らせる。同じ定義の置き直しでは、知らせ直さない。
	wrong.Description = "まだ直っていない"
	mustDo(t, overrides.Set(ctx, wrong, deploymentHeader.Source))
	if err := recording.Reload(ctx, targets); !errors.As(err, &notObserved) {
		t.Errorf("Reload with the same mistake in an edited probe = %v, want a NotObservedError", err)
	}
	mustDo(t, recording.Reload(ctx, targets))
	mustDo(t, overrides.Set(ctx, mine, deploymentHeader.Source))
	mustDo(t, recording.Reload(ctx, targets))
	fake.Run(kcmProcess, workqueueAdd("default/web"))
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	if len(tr.Steps) != 1 || tr.Steps[0].Probe != mine.ID {
		t.Errorf("steps = %+v, want one step of the fixed %q", tr.Steps, mine.ID)
	}
	us := tr.Result.Unplaced[kcm]
	if len(us) != 1 || us[0].Probe.ID != mine.ID || us[0].Removed || us[0].Since.IsZero() || !us[0].Until.After(us[0].Since) {
		t.Errorf("result unplaced = %+v, want %q observed from a time after it was rejected", us, mine.ID)
	}
}

// 記録を始めたときに断られた定義を途中で外したら、完了したトレースで分かるように、外した時刻を残す。
func TestRecordTellsProbesFixedDuringTheRecording(t *testing.T) {
	ctx := testContext(t)
	first := domain.Probe{ID: "first", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "first"}
	broken := domain.Probe{ID: "broken", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "broken"}
	tracer := tracerfake.New(kcmProcess)
	tracer.Reject(broken.ID, "no variable a")
	overrides := usecase.NewProbeOverrides(probefake.New(first))
	mustDo(t, overrides.Set(ctx, broken, deploymentHeader.Source))
	rec := newRecorder(t, usecase.RecorderConfig{Tracer: tracer, Probes: overrides, Store: storefake.New()})
	targets := []usecase.Target{{Process: kcmProcess, Source: deploymentHeader.Source}}
	recording, err := rec.Start(ctx, deploymentHeader, targets)
	mustDo(t, err)
	mustDo(t, overrides.Remove(ctx, kcm, broken.ID, deploymentHeader.Source))
	mustDo(t, recording.Reload(ctx, targets))
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	if us := tr.Header.Unplaced[kcm]; len(us) != 1 || us[0].Probe.ID != broken.ID {
		t.Errorf("header unplaced = %+v, want %q", tr.Header.Unplaced, broken.ID)
	}
	if us := tr.Result.Unplaced[kcm]; len(us) != 1 || us[0].Probe.ID != broken.ID || !us[0].Since.IsZero() || us[0].Until.IsZero() || !us[0].Removed {
		t.Errorf("result unplaced = %+v, want %q removed during the recording", us, broken.ID)
	}
}

// unknownVariableTracer は、条件が condition の定義を、変数 name が見えないという原因で断る Tracer。
type unknownVariableTracer struct {
	port.Tracer
	condition, name string
}

func (u unknownVariableTracer) Attach(ctx context.Context, proc domain.Process) (port.TraceSession, error) {
	s, err := u.Tracer.Attach(ctx, proc)
	return unknownVariableSession{TraceSession: s, t: u}, err
}

type unknownVariableSession struct {
	port.TraceSession
	t unknownVariableTracer
}

func (s unknownVariableSession) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	var kept []domain.Probe
	var rejected []domain.RejectedProbe
	for _, p := range probes {
		if p.Condition == s.t.condition {
			rejected = append(rejected, domain.NewRejectedProbe(p.ID, &domain.RejectError{
				Cause: domain.RejectVariableMissing, Variables: []string{s.t.name}, Err: domain.ErrInvalidArgument,
			}))
			continue
		}
		kept = append(kept, p)
	}
	more, err := s.TraceSession.SetProbes(ctx, kept)
	return append(rejected, more...), err
}

// probesTracer は、最後に SetProbes に渡された定義と、外したセッションの数を覚える Tracer。
type probesTracer struct {
	port.Tracer
	set      []domain.Probe
	detached int
}

func (p *probesTracer) Attach(ctx context.Context, proc domain.Process) (port.TraceSession, error) {
	s, err := p.Tracer.Attach(ctx, proc)
	return probesSession{TraceSession: s, t: p}, err
}

type probesSession struct {
	port.TraceSession
	t *probesTracer
}

func (s probesSession) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	s.t.set = probes
	return s.TraceSession.SetProbes(ctx, probes)
}

func (s probesSession) Detach(ctx context.Context) error {
	s.t.detached++
	return s.TraceSession.Detach(ctx)
}
