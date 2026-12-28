package usecasetest_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	debuggerfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/fake"
	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	probecatalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/probecatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// swappableTargets は、テストが入れ替えられる動いているプロセスの一覧。起動し直しを模す。
type swappableTargets struct {
	mu      sync.Mutex
	targets []usecase.Target
}

func (s *swappableTargets) Targets() []usecase.Target {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.targets)
}

func (s *swappableTargets) set(processes ...domain.Process) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.targets = nil
	for _, p := range processes {
		s.targets = append(s.targets, usecase.Target{Process: p})
	}
}

// countingDebugger は、アタッチと取り外しの回数と、ブレークポイントを置いたプロセスを数える。
type countingDebugger struct {
	port.Debugger
	mu       sync.Mutex
	attaches []domain.Process
	detaches int
	// placed は、SetBreakpoint が成功したプロセス（置いた順、重ねて入る）。
	placed []domain.Process
	// rejected は、SetBreakpoint が断る場所（ビルドし直して行が合わなくなったときのまね）。
	rejected []domain.Location
}

// reject は、loc に置こうとすると断るようにする。
func (d *countingDebugger) reject(loc domain.Location) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rejected = append(d.rejected, loc)
}

// acceptAll は、断る場所をなくす。
func (d *countingDebugger) acceptAll() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rejected = nil
}

func (d *countingDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	s, err := d.Debugger.Attach(ctx, p)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.attaches = append(d.attaches, p)
	return &countingSession{DebugSession: s, d: d, p: p}, nil
}

// placedOn は、p にブレークポイントを置いたかを返す。
func (d *countingDebugger) placedOn(p domain.Process) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Contains(d.placed, p)
}

func (d *countingDebugger) counts() (attaches []domain.Process, detaches int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.attaches), d.detaches
}

type countingSession struct {
	port.DebugSession
	d *countingDebugger
	p domain.Process
}

func (s *countingSession) SetBreakpoint(ctx context.Context, loc domain.Location) (domain.Breakpoint, error) {
	s.d.mu.Lock()
	rejected := slices.Contains(s.d.rejected, loc)
	s.d.mu.Unlock()
	if rejected {
		return domain.Breakpoint{}, fmt.Errorf("could not find statement: %w", domain.ErrLineNotInBinary)
	}
	bp, err := s.DebugSession.SetBreakpoint(ctx, loc)
	if err == nil {
		s.d.mu.Lock()
		s.d.placed = append(s.d.placed, s.p)
		s.d.mu.Unlock()
	}
	return bp, err
}

func (s *countingSession) Detach(ctx context.Context) error {
	s.d.mu.Lock()
	s.d.detaches++
	s.d.mu.Unlock()
	return s.DebugSession.Detach(ctx)
}

var (
	bpKCM          = domain.Process{Component: kcm, PID: 10}
	bpKCMRestarted = domain.Process{Component: kcm, PID: 11}
	bpEtcd         = domain.Process{Component: etcd, PID: 20}
	bpLocation     = domain.Location{Function: "bpLocation"}
	bpFrame        = domain.Frame{Function: "bpLocation", File: "pkg/controller/deployment/deployment_controller.go", Line: 590}
	// bpLineProbe は、kube-controller-manager の関数の途中の行を観測する箇所。bpEntryProbe は関数の入口を観測する。
	bpLineProbe  = domain.Probe{ID: "kcm-line", Component: kcm, Function: "bpLocation", File: "pkg/controller/deployment/sync.go", Line: 233, StepKind: "step"}
	bpEntryProbe = domain.Probe{ID: "kcm-entry", Component: kcm, Function: "bpLocation", StepKind: "step"}
)

// breakpointsSetup は、kube-controller-manager と etcd のフェイクのプロセスにアタッチする Breakpoints と、その部品。
type breakpointsSetup struct {
	b        *usecase.Breakpoints
	debugger *debuggerfake.Debugger
	counting *countingDebugger
	targets  *swappableTargets
	events   <-chan domain.UIEvent
	errs     chan error
}

func newBreakpointsSetup(t *testing.T) *breakpointsSetup {
	t.Helper()
	s := &breakpointsSetup{
		debugger: debuggerfake.New(bpKCM, bpKCMRestarted, bpEtcd, gbScheduler),
		targets:  &swappableTargets{},
		errs:     make(chan error, 16),
	}
	s.counting = &countingDebugger{Debugger: s.debugger}
	s.targets.set(bpKCM, bpEtcd)
	publisher := publisherfake.New()
	events, err := publisher.Subscribe(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	s.events = events
	s.b, err = usecase.NewBreakpoints(usecase.BreakpointsConfig{
		Debugger: s.counting,
		Targets:  s.targets,
		Events:   publisher,
		Now:      func() time.Time { return deploymentHeader.StartedAt },
		OnError:  func(err error) { s.errs <- err },
		Probes:   probecatalogfake.New(bpLineProbe, bpEntryProbe),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.b.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

// next は、次のイベントを待って、その種類と Data を v に読んで返す。
// next は次のイベントを v に読み、その種類を返す。skipChanged なら、breakpoint-changed のイベントを読み飛ばす。
func (s *breakpointsSetup) next(t *testing.T, v any, skipChanged bool) domain.UIEventKind {
	t.Helper()
	for {
		kind, data := s.nextEvent(t)
		if skipChanged && kind == domain.UIEventBreakpointChanged {
			continue
		}
		if err := json.Unmarshal(data, v); err != nil {
			t.Fatalf("decode %s event: %v", kind, err)
		}
		return kind
	}
}

func (s *breakpointsSetup) nextEvent(t *testing.T) (domain.UIEventKind, []byte) {
	t.Helper()
	select {
	case e := <-s.events:
		return e.Kind, e.Data
	case err := <-s.errs:
		t.Fatalf("breakpoints reported %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no breakpoint event within 5s")
	}
	return "", nil
}

func (s *breakpointsSetup) set(t *testing.T, c domain.ComponentName, loc domain.Location) usecase.BreakpointInfo {
	t.Helper()
	info, err := s.b.Set(t.Context(), c, loc)
	if err != nil {
		t.Fatalf("Set(%s, %+v): %v", c, loc, err)
	}
	return info
}

func (s *breakpointsSetup) waitStopped(t *testing.T) usecase.BreakpointStoppedEvent {
	t.Helper()
	var ev usecase.BreakpointStoppedEvent
	if kind := s.next(t, &ev, true); kind != domain.UIEventBreakpointStopped {
		t.Fatalf("event = %s, want %s", kind, domain.UIEventBreakpointStopped)
	}
	return ev
}

func (s *breakpointsSetup) waitContinued(t *testing.T) usecase.BreakpointContinuedEvent {
	t.Helper()
	var ev usecase.BreakpointContinuedEvent
	if kind := s.next(t, &ev, true); kind != domain.UIEventBreakpointContinued {
		t.Fatalf("event = %s, want %s", kind, domain.UIEventBreakpointContinued)
	}
	return ev
}

// waitChanged は、次のイベントが breakpoint-changed であることを確かめて返す。
func (s *breakpointsSetup) waitChanged(t *testing.T) usecase.BreakpointChangedEvent {
	t.Helper()
	var ev usecase.BreakpointChangedEvent
	if kind := s.next(t, &ev, false); kind != domain.UIEventBreakpointChanged {
		t.Fatalf("event = %s, want %s", kind, domain.UIEventBreakpointChanged)
	}
	return ev
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s within 5s", what)
	}
}

// 置いたブレークポイントで止まったら知らせ、止まっているあいだはスタックと値を返し、続きを実行したら知らせる。
func TestBreakpointsStopInspectContinue(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	info := s.set(t, kcm, bpLocation)
	if info.Component != kcm || info.Location != bpLocation || info.ID == "" {
		t.Fatalf("Set = %+v", info)
	}

	deployment := domain.Value{Name: "d", Type: "*apps.Deployment", Ref: "ref-d"}
	resumed := s.debugger.Hit(bpKCM, debuggerfake.Call{
		Goroutine: 7,
		Stack:     []domain.Frame{bpFrame, {Function: "processNextWorkItem"}},
		Values:    []domain.FrameValues{{Args: []domain.Value{deployment}}, {}},
		Refs:      map[domain.ValueRef]domain.Value{"ref-d": {Name: "d", Text: "nginx"}},
	})
	stopped := s.waitStopped(t)
	want := usecase.BreakpointStoppedEvent{BreakpointID: string(info.ID), Component: string(kcm), Goroutine: 7}
	stopped.Time = time.Time{}
	if stopped != want {
		t.Fatalf("stopped event = %+v, want %+v", stopped, want)
	}
	if stops := s.b.Stops(); len(stops) != 1 || stops[0].Breakpoint != info.ID || stops[0].Component != kcm || stops[0].Goroutine != 7 {
		t.Fatalf("Stops = %+v", stops)
	}

	frames, values, err := s.b.Stack(ctx, kcm, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || frames[0] != bpFrame || len(values) != 2 || values[0].Args[0].Name != "d" {
		t.Fatalf("Stack = %+v, %+v", frames, values)
	}
	if frames, _, err := s.b.Stack(ctx, kcm, 1); err != nil || len(frames) != 1 {
		t.Fatalf("Stack(depth 1) = %+v, %v", frames, err)
	}
	if v, err := s.b.LoadValue(ctx, kcm, "ref-d"); err != nil || v.Text != "nginx" {
		t.Fatalf("LoadValue = %+v, %v", v, err)
	}
	if _, _, err := s.b.Stack(ctx, etcd, 0); !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("Stack(etcd) error = %v, want ErrNotReady", err)
	}

	if err := s.b.Continue(ctx, kcm); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, resumed, "the process did not resume")
	if ev := s.waitContinued(t); ev.Component != string(kcm) || !ev.Time.Equal(deploymentHeader.StartedAt) {
		t.Fatalf("continued event = %+v", ev)
	}
	if stops := s.b.Stops(); len(stops) != 0 {
		t.Fatalf("Stops after Continue = %+v", stops)
	}
	if err := s.b.Continue(ctx, kcm); !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("second Continue error = %v, want ErrNotReady", err)
	}

	// 続きを実行したあとも、同じブレークポイントでまた止まる。
	s.debugger.Hit(bpKCM, debuggerfake.Call{Goroutine: 8, Stack: []domain.Frame{bpFrame}})
	if ev := s.waitStopped(t); ev.Goroutine != 8 {
		t.Fatalf("second stop = %+v", ev)
	}
}

// デバッガは、そのコンポーネントで最初のブレークポイントを置いたときにアタッチし、最後のものを外したら外す。
// 止まっているときに最後のものを外すと、動き出したことを知らせる。
func TestBreakpointsAttachLifetime(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	first := s.set(t, kcm, bpLocation)
	second := s.set(t, kcm, domain.Location{File: "pkg/controller/deployment/sync.go", Line: 42})
	third := s.set(t, etcd, domain.Location{Function: "(*EtcdServer).Txn"})
	if first.ID == second.ID || second.ID == third.ID {
		t.Fatalf("IDs are not unique: %s %s %s", first.ID, second.ID, third.ID)
	}
	if got := s.b.List(); !reflect.DeepEqual(got, []usecase.BreakpointInfo{first, second, third}) {
		t.Fatalf("List = %+v", got)
	}
	if attaches, detaches := s.counting.counts(); !slices.Equal(attaches, []domain.Process{bpKCM, bpEtcd}) || detaches != 0 {
		t.Fatalf("attaches = %v, detaches = %d", attaches, detaches)
	}

	resumed := s.debugger.Hit(bpKCM, debuggerfake.Call{Goroutine: 3, Stack: []domain.Frame{bpFrame}})
	s.waitStopped(t)
	if err := s.b.Clear(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, detaches := s.counting.counts(); detaches != 0 {
		t.Fatalf("detached while a breakpoint remains")
	}
	if err := s.b.Clear(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, resumed, "the process did not resume after the last breakpoint was cleared")
	if ev := s.waitContinued(t); ev.Component != string(kcm) {
		t.Fatalf("continued event = %+v", ev)
	}
	if _, detaches := s.counting.counts(); detaches != 1 {
		t.Fatalf("detaches = %d, want 1", detaches)
	}
	if got := s.b.List(); !reflect.DeepEqual(got, []usecase.BreakpointInfo{third}) {
		t.Fatalf("List after Clear = %+v", got)
	}
	if err := s.b.Clear(ctx, first.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Clear(cleared) error = %v, want ErrNotFound", err)
	}
}

// プロセスが起動し直されたら、Refresh でアタッチし直し、同じ ID のブレークポイントを置き直す。
func TestBreakpointsFollowRestartedProcess(t *testing.T) {
	s := newBreakpointsSetup(t)
	info := s.set(t, kcm, bpLocation)

	s.targets.set(bpEtcd)
	if err := s.b.Refresh(t.Context()); err != nil {
		t.Fatalf("Refresh while stopped: %v", err)
	}
	pending := info
	pending.State = usecase.BreakpointPending
	if got := s.b.List(); !reflect.DeepEqual(got, []usecase.BreakpointInfo{pending}) {
		t.Fatalf("List while not running = %+v", got)
	}

	s.targets.set(bpKCMRestarted, bpEtcd)
	if err := s.b.Refresh(t.Context()); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if attaches, detaches := s.counting.counts(); !slices.Equal(attaches, []domain.Process{bpKCM, bpKCMRestarted}) || detaches != 1 {
		t.Fatalf("attaches = %v, detaches = %d", attaches, detaches)
	}
	s.debugger.Hit(bpKCMRestarted, debuggerfake.Call{Goroutine: 5, Stack: []domain.Frame{bpFrame}})
	if ev := s.waitStopped(t); ev.BreakpointID != string(info.ID) || ev.Goroutine != 5 {
		t.Fatalf("stop after restart = %+v", ev)
	}
}

// watchedTargets は、テストが通知を送る TargetWatcher を足した swappableTargets。
type watchedTargets struct {
	*swappableTargets
	changes chan struct{}
}

func (w watchedTargets) WatchTargets(ctx context.Context) <-chan struct{} {
	out := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.changes:
				select {
				case out <- struct{}{}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out
}

// Follow は、記録の対象が変わったと知らされるたびに、起動し直したプロセスにアタッチし直して置き直す（#342）。
func TestBreakpointsFollowTargetChanges(t *testing.T) {
	s := newBreakpointsSetup(t)
	info := s.set(t, kcm, bpLocation)
	w := watchedTargets{swappableTargets: s.targets, changes: make(chan struct{})}
	ctx, cancel := context.WithCancel(t.Context())
	followed := make(chan error, 1)
	go func() { followed <- s.b.Follow(ctx, w) }()

	s.targets.set(bpKCMRestarted, bpEtcd)
	w.changes <- struct{}{}
	// アタッチしたあとに置き直すので、アタッチではなく置き終えたことを待ってから当てる（#447）。
	deadline := time.Now().Add(10 * time.Second)
	for !s.counting.placedOn(bpKCMRestarted) {
		if time.Now().After(deadline) {
			t.Fatal("Follow did not set the breakpoint on the restarted process")
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.debugger.Hit(bpKCMRestarted, debuggerfake.Call{Goroutine: 7, Stack: []domain.Frame{bpFrame}})
	if ev := s.waitStopped(t); ev.BreakpointID != string(info.ID) {
		t.Fatalf("stop after restart = %+v, want breakpoint %s", ev, info.ID)
	}

	cancel()
	if err := <-followed; !errors.Is(err, context.Canceled) {
		t.Errorf("Follow after cancel = %v, want context.Canceled", err)
	}
}

// Set も、起動し直したプロセスにアタッチし直して、前のブレークポイントを置き直す。
func TestBreakpointsSetAfterRestart(t *testing.T) {
	s := newBreakpointsSetup(t)
	old := s.set(t, kcm, bpLocation)
	s.targets.set(bpKCMRestarted, bpEtcd)
	s.set(t, kcm, domain.Location{Function: "syncReplicaSet"})
	s.debugger.Hit(bpKCMRestarted, debuggerfake.Call{Goroutine: 9, Stack: []domain.Frame{bpFrame}})
	if ev := s.waitStopped(t); ev.BreakpointID != string(old.ID) {
		t.Fatalf("stop after restart = %+v, want breakpoint %s", ev, old.ID)
	}
}

// 受け付けない入力、動いていないコンポーネント、アタッチできないプロセスは、それぞれのエラーを返し、何も残さない。
func TestBreakpointsErrors(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	cases := []struct {
		name      string
		component domain.ComponentName
		loc       domain.Location
		want      error
	}{
		{name: "no location", component: kcm, want: domain.ErrInvalidArgument},
		{name: "file without line", component: kcm, loc: domain.Location{File: "a.go"}, want: domain.ErrInvalidArgument},
		{name: "not running", component: "kube-scheduler", loc: bpLocation, want: domain.ErrComponentNotRunning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.b.Set(ctx, c.component, c.loc); !errors.Is(err, c.want) {
				t.Fatalf("Set error = %v, want %v", err, c.want)
			}
		})
	}
	s.targets.set(domain.Process{Component: kcm, PID: 99}, bpEtcd)
	if _, err := s.b.Set(ctx, kcm, bpLocation); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Set on an unknown process error = %v, want ErrNotFound", err)
	}
	if got := s.b.List(); len(got) != 0 {
		t.Fatalf("List = %+v, want none", got)
	}
	if err := s.b.Clear(ctx, "bp-404"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Clear error = %v, want ErrNotFound", err)
	}
	if _, err := s.b.LoadValue(ctx, kcm, "ref"); !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("LoadValue error = %v, want ErrNotReady", err)
	}
	if _, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{}); err == nil {
		t.Fatal("NewBreakpoints without inputs succeeded")
	}
}

// Close はすべてのデバッガを外し、止まっていたものは動き出す。
func TestBreakpointsClose(t *testing.T) {
	s := newBreakpointsSetup(t)
	s.set(t, kcm, bpLocation)
	s.set(t, etcd, domain.Location{Function: "(*EtcdServer).Txn"})
	resumed := s.debugger.Hit(bpKCM, debuggerfake.Call{Goroutine: 1, Stack: []domain.Frame{bpFrame}})
	s.waitStopped(t)
	if err := s.b.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, resumed, "the process did not resume on Close")
	s.waitContinued(t)
	if _, detaches := s.counting.counts(); detaches != 2 {
		t.Fatalf("detaches = %d, want 2", detaches)
	}
	if got := s.b.List(); len(got) != 0 {
		t.Fatalf("List after Close = %+v", got)
	}
}

// silentDebugger は、silent のデバッガを外す要求に、待つのをやめるまで応えないデバッガ。
type silentDebugger struct {
	port.Debugger
	silent domain.ComponentName
}

func (d silentDebugger) Attach(ctx context.Context, p domain.Process) (port.DebugSession, error) {
	s, err := d.Debugger.Attach(ctx, p)
	return silentSession{DebugSession: s, silent: p.Component == d.silent}, err
}

type silentSession struct {
	port.DebugSession
	silent bool
}

func (s silentSession) Detach(ctx context.Context) error {
	if s.silent {
		<-ctx.Done()
	}
	if err := ctx.Err(); err != nil {
		return err // 要求はエージェントに届かない
	}
	return s.DebugSession.Detach(ctx)
}

// 応えないエージェントが1つあっても、Close はほかのコンポーネントからデバッガを外す。外さないと、止まっていたコンポーネントが、次の
// バックエンドまで止まったまま残る。
func TestBreakpointsCloseWithASilentAgent(t *testing.T) {
	for _, silent := range []domain.Process{bpKCM, bpEtcd} {
		inner := debuggerfake.New(bpKCM, bpEtcd)
		targets := &swappableTargets{}
		targets.set(bpKCM, bpEtcd)
		b, err := usecase.NewBreakpoints(usecase.BreakpointsConfig{
			Debugger: silentDebugger{Debugger: inner, silent: silent.Component}, Targets: targets, Events: publisherfake.New(),
		})
		if err != nil {
			t.Fatal(err)
		}
		other := bpKCM
		if silent == bpKCM {
			other = bpEtcd
		}
		for _, p := range []domain.Process{bpKCM, bpEtcd} {
			if _, err := b.Set(t.Context(), p.Component, bpLocation); err != nil {
				t.Fatal(err)
			}
		}
		resumed := inner.Hit(other, debuggerfake.Call{Goroutine: 1, Stack: []domain.Frame{bpFrame}})
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		if err := b.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Close with a silent agent of %s = %v, want DeadlineExceeded", silent.Component, err)
		}
		cancel()
		waitClosed(t, resumed, fmt.Sprintf("%s did not resume while the agent of %s was silent", other.Component, silent.Component))
	}
}

// 0017 の案A: 行で置くブレークポイントが観測する箇所と同じ行なら、止まらないことを Overlaps で知らせる。
func TestBreakpointsOverlapWithProbes(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	onProbe := domain.Location{File: bpLineProbe.File, Line: bpLineProbe.Line}
	info, err := s.b.Set(ctx, kcm, onProbe)
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.ProbeID{bpLineProbe.ID}; !slices.Equal(info.Overlaps, want) {
		t.Errorf("Set on the probe line returned Overlaps %v, want %v", info.Overlaps, want)
	}
	// 呼び出し側が書き換えても、List の値は変わらない。
	info.Overlaps[0] = "changed"
	if got := s.b.List(); len(got) != 1 || !slices.Equal(got[0].Overlaps, []domain.ProbeID{bpLineProbe.ID}) {
		t.Errorf("List returned %+v, want the overlap with %s", got, bpLineProbe.ID)
	}

	for _, tt := range []struct {
		name      string
		component domain.ComponentName
		loc       domain.Location
	}{
		// 1行ずらせば重ならない。
		{"next line", kcm, domain.Location{File: bpLineProbe.File, Line: bpLineProbe.Line + 1}},
		// 関数の名前で置けば、入口の観測する箇所とはアドレスがずれるので確かめない。
		{"function", kcm, domain.Location{Function: bpEntryProbe.Function}},
		// ほかのコンポーネントの観測する箇所とは重ならない。
		{"other component", etcd, onProbe},
	} {
		info, err := s.b.Set(ctx, tt.component, tt.loc)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		if len(info.Overlaps) != 0 {
			t.Errorf("%s: Set returned Overlaps %v, want none", tt.name, info.Overlaps)
		}
	}
}

// 動いていないコンポーネントには、Prepare が場所を覚えて準備中で返す。起動したら置いて、設定済みに変わったことを知らせる。
// 止まると準備中に戻る。
func TestBreakpointsPrepareUntilStart(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	info, err := s.b.Prepare(ctx, scheduler, gbSchedule)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID == "" || info.Component != scheduler || info.Location != gbSchedule || info.State != usecase.BreakpointPending {
		t.Fatalf("Prepare = %+v, want a pending breakpoint", info)
	}
	if got := s.b.List(); !reflect.DeepEqual(got, []usecase.BreakpointInfo{info}) {
		t.Fatalf("List before start = %+v", got)
	}
	if s.counting.placedOn(gbScheduler) {
		t.Fatal("placed before the component started")
	}

	s.targets.set(bpKCM, bpEtcd, gbScheduler)
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointSet) || ev.Error != "" {
		t.Fatalf("changed on start = %+v, want %s set", ev, info.ID)
	}
	if got := s.b.List(); len(got) != 1 || got[0].State != usecase.BreakpointSet || !s.counting.placedOn(gbScheduler) {
		t.Fatalf("List after start = %+v, want it set", got)
	}
	// 状態が変わらない Refresh では知らせない（次のイベントは止まったこと）。
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	resumed := s.debugger.Hit(gbScheduler, debuggerfake.Call{Goroutine: 2, Stack: []domain.Frame{{Function: "schedulePod"}}})
	var stop usecase.BreakpointStoppedEvent
	if kind := s.next(t, &stop, false); kind != domain.UIEventBreakpointStopped || stop.BreakpointID != string(info.ID) {
		t.Fatalf("event after an unchanged Refresh = %s %+v, want %s at %s", kind, stop, domain.UIEventBreakpointStopped, info.ID)
	}
	if err := s.b.Continue(ctx, scheduler); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, resumed, "the process did not resume")
	s.waitContinued(t)

	s.targets.set(bpKCM, bpEtcd)
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointPending) {
		t.Fatalf("changed on stop = %+v, want %s pending", ev, info.ID)
	}
}

// 動いているコンポーネントでは、Prepare は Set と同じ。置けなければ覚えずにエラーを返す。
func TestBreakpointsPrepareRunning(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	info, err := s.b.Prepare(ctx, kcm, bpLocation)
	if err != nil || info.State != usecase.BreakpointSet || !s.counting.placedOn(bpKCM) {
		t.Fatalf("Prepare on a running component = %+v, %v; want it set", info, err)
	}
	if _, err := s.b.Prepare(ctx, kcm, domain.Location{}); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Errorf("Prepare without a location error = %v, want ErrInvalidArgument", err)
	}
	s.counting.reject(gbSync)
	if _, err := s.b.Prepare(ctx, kcm, gbSync); err == nil {
		t.Error("Prepare on a rejected line succeeded")
	}
	s.targets.set(domain.Process{Component: etcd, PID: 99}, bpKCM)
	if _, err := s.b.Prepare(ctx, etcd, gbEtcdPut); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("Prepare on an unknown process error = %v, want ErrNotFound", err)
	}
	if got := s.b.List(); !reflect.DeepEqual(got, []usecase.BreakpointInfo{info}) {
		t.Errorf("List = %+v, want only the first one", got)
	}
}

// 起動し直したプロセスに置けなければ失敗に変わり、理由を添えて知らせる。止まっても失敗のままにし、次に置けたら設定済みに戻る。
func TestBreakpointsFailedOnRestart(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	info := s.set(t, kcm, bpLocation)
	s.counting.reject(bpLocation)
	s.targets.set(bpKCMRestarted, bpEtcd)
	if err := s.b.Refresh(ctx); err == nil {
		t.Fatal("Refresh with a rejected line: got nil error")
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointPending) {
		t.Fatalf("changed on restart = %+v, want pending first", ev)
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointFailed) || !strings.HasPrefix(ev.Error, "could not find statement") ||
		ev.Reason != string(usecase.LineNotInBinary) {
		t.Fatalf("changed on the failed placement = %+v, want failed with the reason", ev)
	}

	s.targets.set(bpEtcd)
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.b.List(); len(got) != 1 || got[0].State != usecase.BreakpointFailed {
		t.Fatalf("List after stop = %+v, want it still failed", got)
	}

	s.counting.acceptAll()
	s.targets.set(bpKCMRestarted, bpEtcd)
	if err := s.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointSet) || ev.Error != "" {
		t.Fatalf("changed on the next start = %+v, want set", ev)
	}
}

// 覚えた場所があるコンポーネントにデバッガをアタッチできなければ、その場所は理由を添えて失敗に変わる。
func TestBreakpointsFailedToAttach(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	info := s.set(t, etcd, gbEtcdPut)
	s.targets.set(bpKCM, domain.Process{Component: etcd, PID: 99})
	if err := s.b.Refresh(ctx); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Refresh with an unknown process error = %v, want ErrNotFound", err)
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointPending) {
		t.Fatalf("changed on restart = %+v, want pending first", ev)
	}
	if ev := s.waitChanged(t); ev.ID != string(info.ID) || ev.State != string(usecase.BreakpointFailed) || ev.Error == "" {
		t.Fatalf("changed on the failed attach = %+v, want failed with the reason", ev)
	}
}

// 終わったプロセスのブレークポイントを外しても、外したものの状態の変化は知らせない。
func TestBreakpointsClearAfterExitIsQuiet(t *testing.T) {
	s := newBreakpointsSetup(t)
	ctx := t.Context()
	info := s.set(t, kcm, bpLocation)
	s.targets.set(bpEtcd)
	if err := s.b.Clear(ctx, info.ID); err != nil {
		t.Fatal(err)
	}
	etcdInfo := s.set(t, etcd, gbEtcdPut)
	s.debugger.Hit(bpEtcd, debuggerfake.Call{Goroutine: 4, Stack: []domain.Frame{{Function: "put"}}})
	var stop usecase.BreakpointStoppedEvent
	if kind := s.next(t, &stop, false); kind != domain.UIEventBreakpointStopped || stop.BreakpointID != string(etcdInfo.ID) {
		t.Fatalf("first event = %s %+v, want %s at %s", kind, stop, domain.UIEventBreakpointStopped, etcdInfo.ID)
	}
}
