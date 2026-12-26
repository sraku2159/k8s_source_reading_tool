//go:build experiment && linux

package ebpf_test

// 実験（Issue #318）: 同じプロセスの同じ関数に、eBPF の uprobe と Delve のブレークポイントを同時に置けるか。
// ふだんのテストではビルドしない（-tags experiment のときだけ）。root と tracefs、手元の dlv が要る。
//
//	mountpoint -q /sys/kernel/tracing || mount -t tracefs nodev /sys/kernel/tracing
//	KAIDOKU_DLV=$(command -v dlv) go test -tags experiment -run TestCoexistWithDelve -count=1 -v ./internal/adapter/tracer/ebpf/
//
// dlv のバージョンは、対象をビルドする Go（テストを動かしている Go）に合うもの（delve.yaml）にする。

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/delve"
	tracer "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/testtarget"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracer/ebpf/uprobe"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

func TestCoexistWithDelve(t *testing.T) {
	requireEBPF(t)
	dlv := os.Getenv("KAIDOKU_DLV")
	if dlv == "" {
		dlv = "dlv"
	}
	for _, b := range []testtarget.Build{{}, {Optimized: true}} {
		for _, place := range []string{"function", "same-address"} {
			// 比べるための基準: eBPF を付けずに Delve だけ。
			t.Run(fmt.Sprintf("%s/%s/delve-only", b, place), func(t *testing.T) { coexist(t, b, uprobe.PMU, place, "delve-only", dlv) })
			for _, how := range []uprobe.Method{uprobe.PMU, uprobe.Tracefs} {
				for _, order := range []string{"ebpf-first", "delve-first"} {
					name := fmt.Sprintf("%s/%s/%s/%s", b, place, map[uprobe.Method]string{uprobe.PMU: "pmu", uprobe.Tracefs: "tracefs"}[how], order)
					t.Run(name, func(t *testing.T) { coexist(t, b, how, place, order, dlv) })
				}
			}
		}
	}
}

// coexist は、order の順（ebpf-first、delve-first、eBPF を付けない delve-only）でアタッチして確かめる。
// eBPF は handle の入口、行、戻りに uprobe を置く。Delve のブレークポイントは、place が function なら関数の名前で
// 置く（Delve はスタックを確かめる前置きのあとに置くので、入口の uprobe とアドレスがずれる）。same-address なら
// 行の uprobe と同じ行（同じアドレス）に置く。
func coexist(t *testing.T, b testtarget.Build, how uprobe.Method, place, order string, dlv string) {
	tg := startTarget(t, b)
	line := lineProbe(t, b)
	loc := domain.Location{Function: probeFunction}
	if place == "same-address" {
		loc = domain.Location{File: targetFile, Line: line.Line}
	}
	// 同じアドレスでは、uprobe が先に割り込みを受け取り、Delve には届かないと見込む（結果は実験 0017）。
	wantStop := place == "function" || order == "delve-only"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	var ts port.TraceSession
	attachEBPF := func() {
		s, err := tracer.NewTracer(tracer.Config{Method: how}).Attach(ctx, tg.process)
		if err != nil {
			t.Fatalf("attach eBPF: %v", err)
		}
		if err := contract.SetProbes(ctx, s, []domain.Probe{probe(), line, returnProbe()}); err != nil {
			t.Fatalf("set probes: %v", err)
		}
		ts = s
		t.Cleanup(func() { _ = s.Detach(context.Background()) })
	}
	var ds port.DebugSession
	attachDelve := func() {
		d := delve.NewDebugger(delve.Config{Launcher: func(string) []string { return []string{dlv} }})
		s, err := d.Attach(ctx, tg.process)
		if err != nil {
			t.Fatalf("attach Delve: %v", err)
		}
		if _, err := s.SetBreakpoint(ctx, loc); err != nil {
			t.Fatalf("set breakpoint: %v", err)
		}
		ds = s
	}
	switch order {
	case "ebpf-first":
		attachEBPF()
		attachDelve()
	case "delve-first":
		attachDelve()
		attachEBPF()
	default:
		attachDelve()
	}

	// 1. Delve で止まり（wantStop のとき）、続きを実行すると答えが返り、uprobe の記録も届く。2回くり返す。
	for i := range 2 {
		name := fmt.Sprintf("web-%d", i)
		if _, err := fmt.Fprintln(tg.stdin, name); err != nil {
			t.Fatal(err)
		}
		if !wantStop {
			expectAnswer(t, tg, name)
			select {
			case ev := <-ds.Stopped():
				t.Fatalf("round %d: Delve stopped at the same address as the uprobe: %+v", i, ev)
			case <-time.After(2 * time.Second):
			}
			expectEvent(t, ts, name)
			expectProbe(t, ts, line.ID)
			expectProbe(t, ts, returnProbe().ID)
			continue
		}
		select {
		case ev := <-ds.Stopped():
			frames, _, err := ds.Stack(ctx, ev.Goroutine, 3)
			if err != nil || len(frames) < 3 || frames[0].Function != probeFunction {
				t.Fatalf("round %d: stack at the breakpoint = %+v, %v", i, frames, err)
			}
			// 戻りの uprobe（uretprobe）は戻りアドレスを書き換えるので、呼び出し元が見えるかを確かめる。
			if frames[1].Function != "main.main" || frames[2].Function != "runtime.main" {
				t.Errorf("round %d: callers at the breakpoint = %+v, want main.main, runtime.main", i, frames[1:])
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("round %d: Delve did not stop", i)
		}
		if err := ds.Continue(ctx); err != nil {
			t.Fatalf("round %d: continue: %v", i, err)
		}
		expectAnswer(t, tg, name)
		expectEvent(t, ts, name)
		expectProbe(t, ts, line.ID)
		expectProbe(t, ts, returnProbe().ID)
	}

	// 2. Delve を外したあとも、uprobe の記録が届き、対象は落ちない。
	if err := ds.Detach(ctx); err != nil {
		t.Fatalf("detach Delve: %v", err)
	}
	// Delve が先に置いた同じアドレスの uprobe は、Delve が自分の割り込みを元の命令に戻すと一緒に消える（と見込む）。
	// 観測する箇所を置き直すと戻るかも確かめる。
	if place == "same-address" && order == "delve-first" {
		name := "lost"
		if got, want := tg.send(t, name), fmt.Sprintf("handled %s 13", name); got != want {
			t.Fatalf("after detaching Delve, target answered %q, want %q", got, want)
		}
		expectEvent(t, ts, name)
		expectProbe(t, ts, returnProbe().ID)
		select {
		case e := <-ts.Events():
			t.Fatalf("unexpected event after the lost line probe: %+v", e)
		case <-time.After(time.Second):
		}
		if err := contract.SetProbes(ctx, ts, nil); err != nil {
			t.Fatal(err)
		}
		if err := contract.SetProbes(ctx, ts, []domain.Probe{probe(), line, returnProbe()}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 3 {
		name := fmt.Sprintf("after-%d", i)
		if got, want := tg.send(t, name), fmt.Sprintf("handled %s 13", name); got != want {
			t.Fatalf("after detaching Delve, target answered %q, want %q", got, want)
		}
		expectEvent(t, ts, name)
		expectProbe(t, ts, line.ID)
		expectProbe(t, ts, returnProbe().ID)
	}
	t.Logf("ok: %s %s %s (Delve stopped: %v)", b, place, order, wantStop)
}

func expectAnswer(t *testing.T, tg *target, name string) {
	t.Helper()
	select {
	case line, ok := <-tg.lines:
		if want := fmt.Sprintf("handled %s 13", name); !ok || line != want {
			t.Fatalf("target answered %q (open %v), want %q", line, ok, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("target did not answer %q", name)
	}
}

func expectEvent(t *testing.T, ts port.TraceSession, name string) {
	t.Helper()
	if ts == nil {
		return
	}
	select {
	case te := <-ts.Events():
		e := eventOf(t, te)
		if e.Extracted["name"] != name {
			t.Fatalf("uprobe event = %+v, want name %q", e, name)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("no uprobe event for %q", name)
	}
}

func expectProbe(t *testing.T, ts port.TraceSession, id domain.ProbeID) {
	t.Helper()
	if ts == nil {
		return
	}
	select {
	case te := <-ts.Events():
		e := eventOf(t, te)
		if e.Probe != id {
			t.Fatalf("event = %+v, want probe %s", e, id)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("no event of probe %s", id)
	}
}
