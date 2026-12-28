//go:build delve_v1_26 || delve_v1_27 || delve_old

// 本物の Delve で動かす Debugger の契約テスト。動かし方は contract_delve_test.go の先頭に書いた。
package delve_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/binfo"
	debuggeragent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/debugger/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/internal/ptracer"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// handleBodyLine は testdata/target/main.go の handle の最初の文（doubled := r.Replicas * 2）の行。
const handleBodyLine = 31

// write は name を1行送り、handle の結果を待たずに戻る。
func (tg *target) write(t *testing.T, name string) {
	t.Helper()
	if _, err := fmt.Fprintln(tg.stdin, name); err != nil {
		t.Fatalf("write to target: %v", err)
	}
}

// answer は、handle が返した結果の行を待つ。
func (tg *target) answer(t *testing.T) string {
	t.Helper()
	select {
	case line, ok := <-tg.lines:
		if !ok {
			t.Fatal("target exited")
		}
		return line
	case <-time.After(contract.WaitTimeout):
		t.Fatal("target did not answer (is it stopped?)")
		return ""
	}
}

func newDebugger(t *testing.T, socketParent string) *delve.Debugger {
	dlv := dlvPath(t)
	return delve.NewDebugger(delve.Config{
		Launcher:     func(string) []string { return []string{dlv} },
		SocketParent: socketParent,
		StartTimeout: time.Minute,
	})
}

func TestDebuggerContract(t *testing.T) {
	contract.RunDebugger(t, func(t *testing.T) contract.DebuggerFixture {
		tg := startTarget(t)
		return contract.DebuggerFixture{
			Debugger: newDebugger(t, t.TempDir()),
			Target:   tg.process,
			Location: domain.Location{Function: probeFunction},
			Function: probeFunction,
			Trigger:  func(t *testing.T) { tg.write(t, "web") },
			Missing:  domain.Process{Component: "target", PID: math.MaxInt32},
		}
	})
}

// 契約に加えて、リポジトリからの相対パスと行でのブレークポイント、深い値を LoadValue で開くこと、
// 続きを実行したあとの参照、止まったまま取り外すと対象が続きを実行すること、ソケットのディレクトリの片付けを確かめる。
func TestDelveDebuggerSession(t *testing.T) {
	tg := startTarget(t)
	parent := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newDebugger(t, parent).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	const file = "internal/adapter/delve/testdata/target/main.go"
	bp, err := s.SetBreakpoint(ctx, domain.Location{File: file, Line: handleBodyLine})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBreakpoint(ctx, domain.Location{}); err == nil {
		t.Error("SetBreakpoint with an empty location succeeded")
	}

	tg.write(t, "web-1")
	stop := waitStop(t, s)
	if stop.Breakpoint != bp.ID || stop.Goroutine == 0 {
		t.Errorf("stop = %+v, want breakpoint %q with a goroutine", stop, bp.ID)
	}
	frames, values, err := s.Stack(ctx, stop.Goroutine, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 2 || frames[0].Function != probeFunction || frames[0].File != file || frames[0].Line != handleBodyLine ||
		frames[1].Function != "main.main" {
		t.Fatalf("stack must start with %s at %s:%d, then main.main, got %+v", probeFunction, file, handleBodyLine, frames)
	}
	if _, _, err := s.Stack(ctx, 1<<40, 0); err == nil {
		t.Error("Stack of an unknown goroutine succeeded")
	}
	// r.Meta.Owner は止まったときに読む範囲の外にあるので、Ref を付けて返す。
	r := findValue(values[0].Args, "r")
	owner := findPath(r, "Meta", "Owner")
	if owner == nil || len(owner.Children) != 1 || owner.Children[0].Ref == "" {
		t.Fatalf("r.Meta.Owner must have an unopened pointee with a Ref, got %+v", r)
	}
	ref := owner.Children[0].Ref
	v, err := s.LoadValue(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if name := findValue(v.Children, "Name"); name == nil || !strings.Contains(name.Text, "owner-web-1") {
		t.Errorf("LoadValue(%q) = %+v, want the owner with Name owner-web-1", ref, v)
	}

	if err := s.Continue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tg.answer(t); got != "handled web-1 6" {
		t.Errorf("target answered %q after Continue", got)
	}
	if _, err := s.LoadValue(ctx, ref); err == nil {
		t.Error("LoadValue with a reference from before Continue succeeded")
	}

	// 止まったまま取り外すと、ブレークポイントが外れて続きを実行する。
	tg.write(t, "web-2")
	waitStop(t, s)
	if err := s.Detach(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tg.answer(t); got != "handled web-2 6" {
		t.Errorf("target answered %q after Detach while stopped", got)
	}
	if got := tg.send(t, "after-detach"); got != "handled after-detach 6" {
		t.Errorf("target answered %q after Detach", got)
	}
	if rest, _ := filepath.Glob(filepath.Join(parent, "*")); len(rest) != 0 {
		t.Errorf("socket directory is left after Detach: %v", rest)
	}
}

// アタッチしている最中に対象が終わると Stopped が閉じ、操作は失敗し、Detach は片付けだけをして成功する。
func TestDelveDebuggerTargetExits(t *testing.T) {
	tg := startTarget(t)
	parent := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newDebugger(t, parent).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	_ = tg.stdin.Close() // 対象は標準入力の終わりで終わる
	select {
	case _, ok := <-s.Stopped():
		if ok {
			t.Fatal("unexpected stop")
		}
	case <-time.After(contract.WaitTimeout):
		t.Fatal("Stopped was not closed after the target exited")
	}
	if _, err := s.SetBreakpoint(ctx, domain.Location{Function: probeFunction}); err == nil {
		t.Error("SetBreakpoint succeeded after the target exited")
	}
	if err := s.Detach(ctx); err != nil {
		t.Errorf("Detach after the target exited: %v", err)
	}
	if rest, _ := filepath.Glob(filepath.Join(parent, "*")); len(rest) != 0 {
		t.Errorf("socket directory is left: %v", rest)
	}
}

// streamCounter は、止まった通知のストリームを求められた回数を数えるエージェント。
type streamCounter struct {
	agent.API
	asked atomic.Int32
}

func (c *streamCounter) Stopped(ctx context.Context, id agent.DebugID) (agent.Feed[domain.StopEvent], error) {
	c.asked.Add(1)
	return c.API.Stopped(ctx, id)
}

// エージェント越しでも、対象が終わるとバックエンドの側の Stopped が閉じ、通知を求め直し続けない。
func TestStoppedEndsAcrossTheAgentWhenTheTargetExits(t *testing.T) {
	tg := startTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	component := tg.process.Component
	a, err := agent.New(agent.Config{
		Components: []domain.ComponentName{component},
		Debugger:   newDebugger(t, t.TempDir()),
		Runtime:    targetRuntime{process: tg.process},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(ctx, component); err != nil {
		t.Fatal(err)
	}
	counter := &streamCounter{API: a}
	d := debuggeragent.New(map[domain.ComponentName]agent.API{component: agentrpctest.Serve(t, counter)})
	s, err := d.Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	_ = tg.stdin.Close() // 対象は標準入力の終わりで終わる
	select {
	case _, ok := <-s.Stopped():
		if ok {
			t.Fatal("unexpected stop")
		}
	case <-time.After(contract.WaitTimeout):
		t.Errorf("Stopped was not closed after the target exited")
	}
	if got := counter.asked.Load(); got > 2 {
		t.Errorf("the agent was asked for the stops %d times, want at most 2", got)
	}
	if err := s.Detach(ctx); err != nil {
		t.Errorf("Detach after the target exited: %v", err)
	}
}

// アタッチした直後や、続きを実行した直後に取り外しても、対象は動き続ける（#925。止めるために送った SIGTRAP が残ると落ちる）。
// 呼んだ側の ctx が終わっていても同じ。
func TestDelveDetachAtOnceKeepsTheTargetRunning(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx       context.Context
		continued bool
	}{
		"after attach":   {ctx: context.Background()},
		"after continue": {ctx: context.Background(), continued: true},
		"canceled":       {ctx: canceled, continued: true},
	} {
		t.Run(name, func(t *testing.T) {
			tg := startTarget(t)
			for i := range 5 { // 取り外しと続きの実行のどちらが先になるかは毎回変わる
				s, err := newDebugger(t, t.TempDir()).Attach(t.Context(), tg.process)
				if err != nil {
					t.Fatal(err)
				}
				if tc.continued {
					if _, err := s.SetBreakpoint(t.Context(), domain.Location{Function: probeFunction}); err != nil {
						t.Fatal(err)
					}
					tg.write(t, "stopped")
					waitStop(t, s)
					if err := s.Continue(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.Detach(tc.ctx); err != nil {
					t.Fatal(err)
				}
				if tc.continued {
					tg.answer(t)
				}
				if got := tg.send(t, "alive"); got != "handled alive 6" {
					t.Fatalf("%d: target answered %q after Detach", i, got)
				}
			}
		})
	}
}

func waitStop(t *testing.T, s port.DebugSession) domain.StopEvent {
	t.Helper()
	select {
	case e, ok := <-s.Stopped():
		if !ok {
			t.Fatal("Stopped was closed")
		}
		return e
	case <-time.After(contract.WaitTimeout):
		t.Fatal("did not stop at the breakpoint")
		return domain.StopEvent{}
	}
}

// findPath は v から、ポインタの先をたどりながら names の順にフィールドを探す。
func findPath(v *domain.Value, names ...string) *domain.Value {
	for _, n := range names {
		for v != nil && len(v.Children) == 1 && findValue(v.Children, n) == nil {
			v = &v.Children[0] // ポインタの先
		}
		if v == nil {
			return nil
		}
		v = findValue(v.Children, n)
	}
	return v
}

// 関数の名前で置いたアドレスを直すと（arm64 で eBPF の入口の uprobe と重なるとき。Issue #531）、外して直したアドレスに
// 置き直し、そこで止まって、関数の名前、引数を読め、続きを実行できる。amd64 では重ならないので、直し方を替えて
// prologue_end の次の命令に置き直させる。
func TestDelveDebuggerMovesFunctionBreakpoint(t *testing.T) {
	tg := startTarget(t)
	bin, err := binfo.Open(tg.process.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	defer bin.Close()
	fs, err := bin.Funcs(probeFunction)
	if err != nil {
		t.Fatal(err)
	}
	var moved []uint64
	next := func(addrs []uint64) ([]uint64, error) {
		out := make([]uint64, len(addrs))
		for i, a := range addrs {
			n, err := bin.InsnAfter(fs[0], a)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		moved = out
		return out, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	s, err := newDebugger(t, t.TempDir()).WithMove(next).Attach(ctx, tg.process)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Detach(ctx)
	bp, err := s.SetBreakpoint(ctx, domain.Location{Function: probeFunction})
	if err != nil {
		t.Fatal(err)
	}
	if len(moved) == 0 {
		t.Fatal("the breakpoint was not moved")
	}

	tg.write(t, "moved")
	stop := waitStop(t, s)
	if stop.Breakpoint != bp.ID {
		t.Errorf("stop = %+v, want breakpoint %q", stop, bp.ID)
	}
	frames, values, err := s.Stack(ctx, stop.Goroutine, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) < 2 || frames[0].Function != probeFunction || frames[1].Function != "main.main" {
		t.Fatalf("stack must start with %s, then main.main, got %+v", probeFunction, frames)
	}
	if name := findPath(findValue(values[0].Args, "r"), "Name"); name == nil || !strings.Contains(name.Text, "moved") {
		t.Errorf("r.Name at %#x = %+v, want moved", moved, name)
	}
	if err := s.Continue(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tg.answer(t); got != "handled moved 6" {
		t.Errorf("target answered %q after Continue", got)
	}
}

// targetRuntime は、もう動いている対象を、エージェントが起動したプロセスとして見せる。Stop は、止める代わりに stop を呼ぶ。
type targetRuntime struct {
	port.ComponentRuntime
	process domain.Process
	stop    func()
}

func (r targetRuntime) Start(context.Context, domain.ComponentName) (domain.Process, error) {
	return r.process, nil
}

func (r targetRuntime) State(context.Context, domain.ComponentName) (domain.ComponentState, error) {
	return domain.StateRunning, nil
}

func (r targetRuntime) Stop(context.Context, domain.ComponentName) error {
	r.stop()
	return nil
}

// バックエンドが、ブレークポイントで止めたまま、外さずにいなくなったときの後始末。ReleaseAttachments で対象が動き出して、もう一度
// アタッチできる。止まったままの対象を止めるときは、先に Delve が外れる（付いたままだと、終わっても対象が残る）。
func TestAgentReleasesAStoppedTarget(t *testing.T) {
	tg := startTarget(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	stopped := false
	a, err := agent.New(agent.Config{
		Components: []domain.ComponentName{tg.process.Component},
		Debugger:   newDebugger(t, t.TempDir()),
		Runtime: targetRuntime{process: tg.process, stop: func() {
			stopped = true
			if tracer, ok := ptracer.Of(tg.process.PID); ok {
				t.Errorf("%s is still attached when the target is stopped", tracer)
			}
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(ctx, tg.process.Component); err != nil {
		t.Fatal(err)
	}
	pause := func(name string) {
		t.Helper()
		id, err := a.AttachDebug(ctx, tg.process)
		if err != nil {
			t.Fatalf("AttachDebug for %s: %v", name, err)
		}
		if _, err := a.SetBreakpoint(ctx, id, domain.Location{Function: probeFunction}); err != nil {
			t.Fatal(err)
		}
		stops, err := a.Stopped(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		tg.write(t, name)
		select {
		case <-stops.C:
		case <-time.After(contract.WaitTimeout):
			t.Fatalf("%s did not stop at the breakpoint", name)
		}
	}

	pause("web-1")
	// 外す前は、次のアタッチがぶつかる。エラーに、だれが付いているかが出る。
	if _, err := a.AttachDebug(ctx, tg.process); err == nil || !strings.Contains(err.Error(), "already attached") {
		t.Errorf("a second AttachDebug = %v, want an error that names the attached process", err)
	}
	if err := a.ReleaseAttachments(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tg.answer(t); got != "handled web-1 6" {
		t.Errorf("target answered %q after ReleaseAttachments", got)
	}
	pause("web-2")
	if err := a.Stop(ctx, tg.process.Component); err != nil || !stopped {
		t.Fatalf("Stop = %v (asked the runtime: %v)", err, stopped)
	}
	if got := tg.answer(t); got != "handled web-2 6" {
		t.Errorf("target answered %q after the debugger was released to stop it", got)
	}
}
