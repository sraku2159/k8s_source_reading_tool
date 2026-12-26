package usecasetest_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	nodesfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/nodesimulator/fake"
	podsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/podsimulator/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// TestStartPreparesNodesAfterComponents は、要件の「Node を模擬する方法を使い、kube-scheduler が Pod を Node に
// 割り当てるところまで追跡できるようにする」の、Node を用意する順序を確かめる。すべて起動してから、送信より前に
// Node をそろえる。
func TestStartPreparesNodesAfterComponents(t *testing.T) {
	nodes := nodesfake.New()
	h := newHarness(t, withNodes(nodes))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got, ok := nodes.Observe(ctx); !ok || !got.Ready {
		t.Errorf("node after Start = %+v, %v; want a ready node", got, ok)
	}
	steps := succeededSteps(h.progress())
	prepared := slices.Index(steps, usecase.StepPrepareNodes)
	if prepared < 0 || slices.Contains(steps[prepared:], usecase.StepStart) {
		t.Errorf("succeeded steps = %v, want %s after every %s", steps, usecase.StepPrepareNodes, usecase.StepStart)
	}
}

// Node をそろえられなければ Start は失敗し、コンポーネントは動いたまま残る。
func TestStartFailsWhenNodesCannotBePrepared(t *testing.T) {
	nodes := nodesfake.New()
	broken := errors.New("apiserver unreachable")
	nodes.Fail(broken)
	h := newHarness(t, withNodes(nodes))
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); !errors.Is(err, broken) {
		t.Fatalf("Start = %v, want %v", err, broken)
	}
	h.expectAll(ctx, domain.StateRunning)
}

// Node を模擬しない構成（Nodes が nil）では、Node の手順を飛ばす。
func TestStartWithoutNodes(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if steps := succeededSteps(h.progress()); slices.Contains(steps, usecase.StepPrepareNodes) {
		t.Errorf("succeeded steps = %v, want no %s", steps, usecase.StepPrepareNodes)
	}
}

type targetsFunc func() []usecase.Target

func (f targetsFunc) Targets() []usecase.Target { return f() }

// KeepNodes は、動いているコンポーネントがあるあいだだけ、通知のたびに Node をそろえ、結果が変わったときだけ
// 知らせる。
func TestKeepNodes(t *testing.T) {
	nodes := nodesfake.New()
	running := false
	// asked は、KeepNodes が動いているコンポーネントを尋ねるたびに、答えを待つ。テストが答えるので、1回ずつ進む。
	asked := make(chan chan bool)
	ticks := make(chan time.Time)
	changes := make(chan error, 10)
	ctx, cancel := context.WithCancel(testContext(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		usecase.KeepNodes(ctx, usecase.NodeKeepingConfig{
			Nodes: nodes,
			Targets: targetsFunc(func() []usecase.Target {
				answer := make(chan bool)
				asked <- answer
				if <-answer {
					return []usecase.Target{{Process: domain.Process{Component: "kube-apiserver", PID: 1}}}
				}
				return nil
			}),
			Ticks:    ticks,
			OnChange: func(err error) { changes <- err },
		})
	}()
	// round は1回分を進め、その回の Sync が終わるのを待つ（次の tick を受け取れば前の回は終わっている）。
	round := func() {
		ticks <- time.Time{}
		(<-asked) <- running
	}

	round()
	round()
	running = true
	round()
	round()
	broken := errors.New("apiserver unreachable")
	nodes.Fail(broken)
	round()
	round()
	nodes.Fail(nil)
	round()
	ticks <- time.Time{} // 前の回の Sync が終わったことを確かめる。
	cancel()
	go func() {
		for {
			select {
			case answer := <-asked:
				answer <- false
			case <-done:
				return
			}
		}
	}()
	<-done

	if n := nodes.Syncs(); n != 5 {
		t.Errorf("Syncs = %d, want 5 (none while nothing runs)", n)
	}
	close(changes)
	var got []error
	for err := range changes {
		got = append(got, err)
	}
	if len(got) != 2 || !errors.Is(got[0], broken) || got[1] != nil {
		t.Errorf("changes = %v, want [%v <nil>]", got, broken)
	}
}

// Pods があれば、Node をそろえられた回にだけ、続けて Pod をそろえる。Pod の失敗も OnChange で知らせる。
func TestKeepNodesSyncsPodsAfterNode(t *testing.T) {
	nodes := nodesfake.New()
	pods := podsfake.New()
	pods.AddPod(context.Background(), "a", podsfake.OnNode)
	// asked は、KeepNodes が動いているコンポーネントを尋ねるたびに、答えを待つ。テストが答えるので、1回ずつ進む。
	asked := make(chan chan bool)
	ticks := make(chan time.Time)
	changes := make(chan error, 10)
	ctx, cancel := context.WithCancel(testContext(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		usecase.KeepNodes(ctx, usecase.NodeKeepingConfig{
			Nodes: nodes,
			Pods:  pods,
			Targets: targetsFunc(func() []usecase.Target {
				answer := make(chan bool)
				asked <- answer
				if <-answer {
					return []usecase.Target{{Process: domain.Process{Component: "kube-apiserver", PID: 1}}}
				}
				return nil
			}),
			Ticks:    ticks,
			OnChange: func(err error) { changes <- err },
		})
	}()
	// round は、そろえる回を1回進め、続けて何もしない回を1回進める（何もしない回が始まれば、前の回の Sync は終わっている）。
	// 戻ったときには KeepNodes は次の通知を待っているので、フェイク実装の失敗を安全に変えられる。
	round := func() {
		for _, running := range []bool{true, false} {
			ticks <- time.Time{}
			(<-asked) <- running
		}
	}

	round()
	nodeDown := errors.New("apiserver unreachable")
	nodes.Fail(nodeDown)
	round()
	nodes.Fail(nil)
	podDown := errors.New("agent unreachable")
	pods.Fail(podDown)
	round()
	pods.Fail(nil)
	round()
	cancel()
	<-done

	if got, ok := pods.Observe(ctx, "a"); !ok || !got.Running {
		t.Errorf("pod a = %+v, %v; want running", got, ok)
	}
	if n := pods.Syncs(); n != 3 {
		t.Errorf("pod Syncs = %d, want 3 (none in the round the node failed)", n)
	}
	close(changes)
	var got []error
	for err := range changes {
		got = append(got, err)
	}
	// Node が失敗した次の回は Pod が失敗するので、失敗が続いたまま（知らせない）で、Pod が直った回に nil を知らせる。
	if len(got) != 2 || !errors.Is(got[0], nodeDown) || got[1] != nil {
		t.Errorf("changes = %v, want [%v <nil>]", got, nodeDown)
	}
}

// Nodes か Targets がなければ、何もせずにすぐ戻る。
func TestKeepNodesWithoutInputs(t *testing.T) {
	ctx := testContext(t)
	usecase.KeepNodes(ctx, usecase.NodeKeepingConfig{Targets: targetsFunc(func() []usecase.Target { return nil })})
	usecase.KeepNodes(ctx, usecase.NodeKeepingConfig{Nodes: nodesfake.New()})
}
