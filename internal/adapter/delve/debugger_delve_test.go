//go:build delve_v1_26 || delve_v1_27

// 本物の Delve で動かす Debugger の契約テスト。動かし方は contract_delve_test.go の先頭に書いた。
package delve_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// handleBodyLine は testdata/target/main.go の handle の最初の文（doubled := r.Replicas * 2）の行。
const handleBodyLine = 29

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
	// r.Meta.Owner は止まったときに読む深さより深いので、Ref を付けて返す。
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

// 取り付けている最中に対象が終わると Stopped が閉じ、操作は失敗し、Detach は片付けだけをして成功する。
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
