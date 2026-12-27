package usecasetest_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	netfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/netobserver/fake"
	probefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	tracerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/fake"
	storefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

const fnAssume = "k8s.io/kubernetes/pkg/scheduler.(*Scheduler).assume"

var (
	schedulerProcess = domain.Process{Component: scheduler, PID: 200, BinaryPath: "/bin/kube-scheduler"}
	schedulerProbe   = domain.Probe{ID: "scheduler-assume", Component: scheduler, Function: fnAssume, Detail: domain.DetailStep, StepKind: "assume"}
)

// startLog は、記録を始めるときの副作用を順に覚える Tracer、NetObserver、TraceStore の元。fail にある操作は、行わずに
// そのエラーを返す。leaked は、取り消された ctx で外そうとした操作。
type startLog struct {
	ops    []string
	fail   map[string]error
	leaked []string
	// onFail は、エラーを返す直前に呼ぶ。nil なら何もしない。
	onFail func()
}

func (l *startLog) do(op string) error {
	l.ops = append(l.ops, op)
	err := l.fail[op]
	if err != nil && l.onFail != nil {
		l.onFail()
	}
	return err
}

func (l *startLog) detach(ctx context.Context, op string) error {
	if ctx.Err() != nil {
		l.leaked = append(l.leaked, op)
	}
	return l.do(op)
}

type loggedTracer struct {
	port.Tracer
	log *startLog
}

func (t loggedTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	name := fmt.Sprintf("%s/%d", p.Component, p.PID)
	if err := t.log.do("attach " + name); err != nil {
		return nil, err
	}
	s, err := t.Tracer.Attach(ctx, p)
	return loggedTraceSession{s, t.log, name}, err
}

type loggedTraceSession struct {
	port.TraceSession
	log  *startLog
	name string
}

func (s loggedTraceSession) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	if err := s.log.do("set " + s.name); err != nil {
		return nil, err
	}
	return s.TraceSession.SetProbes(ctx, probes)
}

func (s loggedTraceSession) Detach(ctx context.Context) error {
	return errors.Join(s.log.detach(ctx, "detach "+s.name), s.TraceSession.Detach(ctx))
}

type loggedNet struct {
	port.NetObserver
	log *startLog
}

func (n loggedNet) Attach(ctx context.Context, c domain.ComponentName) (port.NetSession, error) {
	if err := n.log.do("net " + string(c)); err != nil {
		return nil, err
	}
	s, err := n.NetObserver.Attach(ctx, c)
	return loggedNetSession{s, n.log, string(c)}, err
}

type loggedNetSession struct {
	port.NetSession
	log  *startLog
	name string
}

func (s loggedNetSession) Detach(ctx context.Context) error {
	return errors.Join(s.log.detach(ctx, "detach net "+s.name), s.NetSession.Detach(ctx))
}

type loggedStore struct {
	*storefake.Store
	log *startLog
}

func (s loggedStore) Create(ctx context.Context, header domain.TraceHeader) (domain.TraceID, error) {
	if err := s.log.do("create"); err != nil {
		return "", err
	}
	return s.Store.Create(ctx, header)
}

// 記録の開始は、追跡をすべてアタッチして観測する箇所を置き、接続の観測をアタッチし、最後にトレースを作る。途中で失敗したら、
// 追跡、接続の観測の順に、アタッチした順で外し、トレースを作らない。外すのにも失敗したら、残りを外したうえで、両方のエラーを返す。
// 失敗と同時に ctx が取り消されても外す。
func TestStartUndoesInOrder(t *testing.T) {
	const (
		attachKCM, setKCM     = "attach kube-controller-manager/100", "set kube-controller-manager/100"
		attachSched, setSched = "attach kube-scheduler/200", "set kube-scheduler/200"
		netKCM, netSched      = "net kube-controller-manager", "net kube-scheduler"
		detachKCM             = "detach kube-controller-manager/100"
		detachSched           = "detach kube-scheduler/200"
		detachNetKCM          = "detach net kube-controller-manager"
		detachNetSched        = "detach net kube-scheduler"
	)
	attached := []string{attachKCM, setKCM, attachSched, setSched, netKCM, netSched, "create"}
	cases := []struct {
		name string
		fail []string
		want []string
	}{
		{"succeeds", nil, attached},
		{"first attach", []string{attachKCM}, []string{attachKCM}},
		{"second attach", []string{attachSched}, []string{attachKCM, setKCM, attachSched, detachKCM}},
		{"set probes", []string{setSched}, []string{attachKCM, setKCM, attachSched, setSched, detachKCM, detachSched}},
		{"second net", []string{netSched}, []string{attachKCM, setKCM, attachSched, setSched, netKCM, netSched, detachKCM, detachSched, detachNetKCM}},
		{"create", []string{"create"}, append(slices.Clone(attached), detachKCM, detachSched, detachNetKCM, detachNetSched)},
		{"create and detach", []string{"create", detachKCM, detachNetKCM}, append(slices.Clone(attached), detachKCM, detachSched, detachNetKCM, detachNetSched)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			log := &startLog{fail: map[string]error{}, onFail: cancel}
			for _, op := range c.fail {
				log.fail[op] = errors.New(op + " failed")
			}
			store := storefake.New()
			rec := newRecorder(t, usecase.RecorderConfig{
				Tracer: loggedTracer{tracerfake.New(kcmProcess, schedulerProcess), log},
				Probes: probefake.New(append(slices.Clone(kcmProbes), schedulerProbe)...),
				Net:    loggedNet{netfake.New(kcm, scheduler), log},
				Store:  loggedStore{store, log},
			})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}, {Process: schedulerProcess}})
			if !slices.Equal(log.ops, c.want) {
				t.Errorf("operations = %q, want %q", log.ops, c.want)
			}
			if len(log.leaked) != 0 {
				t.Errorf("%q got a canceled context", log.leaked)
			}
			if len(c.fail) == 0 {
				mustDo(t, err)
				_, err = recording.Stop(ctx)
				mustDo(t, err)
				return
			}
			for _, op := range c.fail {
				if !errors.Is(err, log.fail[op]) {
					t.Errorf("Start = %v, want it to wrap %q", err, log.fail[op])
				}
			}
			if list, err := store.List(testContext(t), domain.TraceFilter{}); err != nil || len(list) != 0 {
				t.Errorf("traces = %+v, %v, want none", list, err)
			}
		})
	}
}

// eagerTracer は、観測する箇所を置いた瞬間に call を起こす Tracer。
type eagerTracer struct {
	*tracerfake.Tracer
	call tracerfake.Call
}

func (e eagerTracer) Attach(ctx context.Context, p domain.Process) (port.TraceSession, error) {
	s, err := e.Tracer.Attach(ctx, p)
	return eagerSession{s, func() { e.Run(p, e.call) }}, err
}

type eagerSession struct {
	port.TraceSession
	run func()
}

func (s eagerSession) SetProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	rejected, err := s.TraceSession.SetProbes(ctx, probes)
	s.run()
	return rejected, err
}

// eagerNet は、アタッチした瞬間に接続が1つ起きる NetObserver。
type eagerNet struct{ *netfake.Observer }

func (n eagerNet) Attach(ctx context.Context, c domain.ComponentName) (port.NetSession, error) {
	s, err := n.Observer.Attach(ctx, c)
	n.Connect(c, serviceFlow())
	return s, err
}

// アタッチしてからトレースができるまでに起きたイベントとアクセスも、落とさずにトレースに残す。ステップの種類も付く。
func TestStartKeepsEventsBeforeTheTraceExists(t *testing.T) {
	ctx := testContext(t)
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: eagerTracer{tracerfake.New(kcmProcess), syncDeployment("default/web")},
		Probes: probefake.New(kcmProbes...), Net: eagerNet{netfake.New(kcm)}, Store: storefake.New(),
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
	mustDo(t, err)
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	if len(tr.Steps) != 1 || tr.Steps[0].Kind != "controller-sync" {
		t.Errorf("steps = %+v, want one controller-sync", tr.Steps)
	}
	if len(tr.Accesses) != 1 || len(tr.Losses) != 0 {
		t.Errorf("accesses = %+v, losses = %+v, want one access and no loss", tr.Accesses, tr.Losses)
	}
}

// 同じコンポーネントのプロセスが2つあれば、追跡は両方に、接続の観測は1つだけアタッチする。追跡の方式が断った定義は、見出しに
// 1度だけ残す。
func TestStartWithTwoProcessesOfOneComponent(t *testing.T) {
	ctx := testContext(t)
	second := domain.Process{Component: kcm, PID: 101, BinaryPath: kcmProcess.BinaryPath}
	good := domain.Probe{ID: "good", Component: kcm, Function: fnWorkqueueAdd, Detail: domain.DetailStep, StepKind: "good"}
	broken := domain.Probe{ID: "broken", Component: kcm, Function: fnSyncDeployment, Detail: domain.DetailStep, StepKind: "broken"}
	tracer := tracerfake.New(kcmProcess, second)
	tracer.Reject(broken.ID, "no variable kye")
	log := &startLog{}
	rec := newRecorder(t, usecase.RecorderConfig{
		Tracer: loggedTracer{tracer, log}, Probes: probefake.New(broken, good), Net: loggedNet{netfake.New(kcm), log}, Store: storefake.New(),
	})
	recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}, {Process: second}})
	mustDo(t, err)
	tracer.Run(kcmProcess, workqueueAdd("default/a"))
	tracer.Run(second, workqueueAdd("default/b"))
	want := []string{
		"attach kube-controller-manager/100", "set kube-controller-manager/100",
		"attach kube-controller-manager/101", "set kube-controller-manager/101", "net kube-controller-manager",
	}
	if !slices.Equal(log.ops, want) {
		t.Errorf("operations = %q, want %q", log.ops, want)
	}
	tr, err := recording.Stop(ctx)
	mustDo(t, err)
	if len(tr.Steps) != 2 {
		t.Errorf("steps = %+v, want one per process", tr.Steps)
	}
	unplaced := map[domain.ComponentName][]domain.UnplacedProbe{kcm: {{Probe: broken, Point: domain.ProbeEntry, Reason: domain.UnplacedRejected, Detail: "no variable kye"}}}
	if !reflect.DeepEqual(tr.Header.Unplaced, unplaced) {
		t.Errorf("header unplaced = %+v, want %+v", tr.Header.Unplaced, unplaced)
	}
}

// lossyTracer は、どのプロセスでも、捨てた数の通知を1つ流してから終わるセッションを返す Tracer。
type lossyTracer struct{ lost domain.LostEvents }

func (l lossyTracer) Attach(context.Context, domain.Process) (port.TraceSession, error) {
	events := make(chan domain.TracerEvent, 1)
	events <- domain.TracerLost(l.lost)
	close(events)
	return lossySession{events}, nil
}

type lossySession struct{ events chan domain.TracerEvent }

func (lossySession) SetProbes(context.Context, []domain.Probe) ([]domain.RejectedProbe, error) {
	return nil, nil
}
func (s lossySession) Events() <-chan domain.TracerEvent { return s.events }
func (lossySession) Detach(context.Context) error        { return nil }

// brokenLossStore は、AppendLoss に失敗する保存先。
type brokenLossStore struct{ *storefake.Store }

var errLossNotStored = errors.New("loss not stored")

func (brokenLossStore) AppendLoss(context.Context, domain.TraceID, domain.TraceLoss) error {
	return errLossNotStored
}

// 捨てた数の通知は、保存してから UI に配信する。配信に失敗しても記録は続ける。保存に失敗したら、配信せず、トレースを
// 途中で終わったものとして完了し、エラーを返す。
func TestRecordWritesLosses(t *testing.T) {
	lost := domain.LostEvents{Component: kcm, Time: deploymentHeader.StartedAt, Count: 3}
	cases := []struct {
		name    string
		publish error
		broken  bool
		want    []domain.UIEventKind
	}{
		{name: "publishes", want: []domain.UIEventKind{domain.UIEventTraceLoss}},
		{name: "publish fails", publish: errors.New("publish failed"), want: []domain.UIEventKind{domain.UIEventTraceLoss}},
		{name: "store fails", broken: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := testContext(t)
			mem := storefake.New()
			var store port.TraceStore = mem
			if c.broken {
				store = brokenLossStore{mem}
			}
			events := &kindPublisher{err: c.publish}
			rec := newRecorder(t, usecase.RecorderConfig{Tracer: lossyTracer{lost}, Probes: probefake.New(kcmProbes...), Store: store, Events: events})
			recording, err := rec.Start(ctx, deploymentHeader, []usecase.Target{{Process: kcmProcess}})
			mustDo(t, err)
			_, err = recording.Stop(ctx)
			if c.broken != errors.Is(err, errLossNotStored) || !c.broken && err != nil {
				t.Errorf("Stop = %v, want the store error: %t", err, c.broken)
			}
			tr, err := mem.Get(ctx, recording.ID())
			mustDo(t, err)
			if tr.Result == nil || tr.Result.Interrupted != c.broken {
				t.Errorf("result = %+v, want interrupted: %t", tr.Result, c.broken)
			}
			if want := []domain.TraceLoss{{ID: "s1", Lost: lost}}; !c.broken && !slices.Equal(tr.Losses, want) {
				t.Errorf("losses = %+v, want %+v", tr.Losses, want)
			}
			if !slices.Equal(events.kinds, c.want) {
				t.Errorf("published %v, want %v", events.kinds, c.want)
			}
		})
	}
}

// kindPublisher は、配信されたイベントの種類を覚え、err を返す EventPublisher。記録の書き手だけが呼ぶので、Stop のあとに読む。
type kindPublisher struct {
	kinds []domain.UIEventKind
	err   error
}

func (p *kindPublisher) Publish(_ context.Context, kind domain.UIEventKind, _ []byte) (domain.UIEventID, error) {
	p.kinds = append(p.kinds, kind)
	return 0, p.err
}
