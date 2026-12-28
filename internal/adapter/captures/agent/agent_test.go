package agent_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agentrpc/agentrpctest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent/agenttest"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/captures/fake"
	runtimefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/contract"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// transports は、バックエンドの側の実装とエージェントのあいだのつなぎ方。同じ契約テストを、同じプロセスの中でも、
// Connect と mTLS の通信越しにも通す。
var transports = []struct {
	name string
	wrap func(*testing.T, boxagent.API) boxagent.API
}{
	{"InProcess", func(_ *testing.T, a boxagent.API) boxagent.API { return a }},
	{"OverConnect", func(t *testing.T, a boxagent.API) boxagent.API { return agentrpctest.Serve(t, a) }},
}

const syncDeployment = "k8s.io/kubernetes/pkg/controller/deployment.(*DeploymentController).syncDeployment"

// laterCaptures は、エージェントがプロセスを起動したあとでフェイク実装を作れるようにする（フェイク実装は、スナップショットを取れるプロセスを
// 作るときに受け取るので、プロセスが決まってから作る）。
type laterCaptures struct{ port.Captures }

// startBox は、フェイクのスナップショットの実装を持つエージェントを起動し、エージェントとそのフェイク実装とプロセスを返す。
func startBox(t *testing.T) (*boxagent.Agent, *fake.Capturer, domain.Process) {
	t.Helper()
	later := &laterCaptures{}
	a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), boxagent.Config{Captures: later})
	inner := fake.New(fake.Process{Process: p, Functions: []string{syncDeployment}})
	later.Captures = inner
	return a, inner, p
}

// Box の中ではフェイクのスナップショットの実装をエージェントにアタッチさせ、バックエンドの側はエージェントの API だけを呼ぶ。
func TestContract(t *testing.T) {
	for _, tr := range transports {
		newFixture := func(t *testing.T) contract.CaptureFixture {
			a, inner, p := startBox(t)
			c := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})
			return contract.CaptureFixture{
				Capturer: c, Store: c, Target: p, Function: syncDeployment,
				Trigger: func(*testing.T) { inner.Hit(p, syncDeployment, 21) },
				// エージェントが起動していないプロセス。
				Missing: domain.Process{Component: agenttest.Component, PID: 999},
				Running: func(*testing.T, domain.Process) bool { return true },
				// フェイク実装は中身を値で持つので、ビルドが消えても変わらない。
				RemoveBuild: func(*testing.T) {},
				LoseBinary:  func(_ *testing.T, id domain.CaptureID) { inner.LoseBinary(id) },
			}
		}
		t.Run(tr.name+"/Capturer", func(t *testing.T) { contract.RunCapturer(t, newFixture) })
		t.Run(tr.name+"/CaptureStore", func(t *testing.T) { contract.RunCaptureStore(t, newFixture) })
	}
}

// Box に置いていないコンポーネントのプロセスのスナップショットは取らない。
func TestCaptureComponentWithoutBox(t *testing.T) {
	a, _, _ := startBox(t)
	c := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: a})
	_, err := c.Capture(t.Context(), domain.Process{Component: "etcd", PID: 1001})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Capture of a component without a box: %v, want ErrNotFound", err)
	}
	if ce := (domain.ComponentError{}); !errors.As(err, &ce) || ce.Component != "etcd" {
		t.Errorf("Capture of a component without a box: %v, want a ComponentError of etcd", err)
	}
}

// バックエンドを起動し直しても（覚えた Box を失っても）、Box にあるスナップショットを一覧から探して開き、消せる。
func TestFindsCapturesAfterRestart(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			a, inner, p := startBox(t)
			api := tr.wrap(t, a)
			ctx := t.Context()
			first := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: api})
			s, err := first.Capture(ctx, p)
			if err != nil {
				t.Fatalf("Capture: %v", err)
			}
			if err := s.SetPlan(ctx, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: syncDeployment, Limit: 1}}}); err != nil {
				t.Fatalf("SetPlan: %v", err)
			}
			inner.Hit(p, syncDeployment, 21)
			e := <-s.Events()
			if e.Kind != domain.CaptureTaken {
				t.Fatalf("first event %v, want a taken capture", e.Kind)
			}
			if err := s.Close(ctx); err != nil {
				t.Fatalf("Close: %v", err)
			}

			again := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: api})
			v, err := again.Open(ctx, e.Capture.ID)
			if err != nil {
				t.Fatalf("Open after restart: %v", err)
			}
			if _, err := v.Goroutines(ctx); err != nil {
				t.Errorf("Goroutines: %v", err)
			}
			if err := v.Close(ctx); err != nil {
				t.Errorf("view Close: %v", err)
			}
			if err := again.Delete(ctx, e.Capture.ID); err != nil {
				t.Fatalf("Delete after restart: %v", err)
			}
			if _, err := again.Open(ctx, e.Capture.ID); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("Open after Delete: %v, want ErrNotFound", err)
			}
		})
	}
}

// 閉じずに放っておいたスナップショットは、エージェントが閉じる。そのあと読むと domain.ErrNotReady なので、呼ぶ側は
// 開き直せる（#975）。
func TestAgentClosesAbandonedView(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			later := &laterCaptures{}
			a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}),
				boxagent.Config{Captures: later, Snapshots: boxagent.SnapshotConfig{ViewIdle: 10 * time.Millisecond}})
			inner := fake.New(fake.Process{Process: p, Functions: []string{syncDeployment}})
			later.Captures = inner
			ctx := t.Context()
			c := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})
			s, err := c.Capture(ctx, p)
			if err != nil {
				t.Fatalf("Capture: %v", err)
			}
			if err := s.SetPlan(ctx, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: syncDeployment, Limit: 1}}}); err != nil {
				t.Fatalf("SetPlan: %v", err)
			}
			inner.Hit(p, syncDeployment, 21)
			v, err := c.Open(ctx, (<-s.Events()).Capture.ID)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			time.Sleep(200 * time.Millisecond)
			if _, err := v.Goroutines(ctx); !errors.Is(err, domain.ErrNotReady) {
				t.Errorf("read an abandoned view = %v, want ErrNotReady", err)
			}
		})
	}
}

// brokenRecords は、目録を読めないスナップショットがある port.Captures。
type brokenRecords struct {
	port.Captures
	broken domain.Unreadable
}

func (b brokenRecords) List(ctx context.Context) ([]domain.Capture, error) {
	list, err := b.Captures.List(ctx)
	return list, errors.Join(err, domain.NewUnreadableError([]domain.Unreadable{b.broken}))
}

// 1つの Box に目録を読めないスナップショットがあっても、ほかは一覧に出て開ける。読めないものは、どのコンポーネントのコンテナの、どの
// ファイルかと理由を返す。
func TestListWithAnUnreadableRecord(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			ctx := t.Context()
			broken := domain.Unreadable{Kind: domain.UnreadableCapture, ID: "broken", Path: "/data/captures/broken.json", Err: errors.New("unexpected end of JSON input")}
			later := &laterCaptures{}
			a, p := agenttest.StartWithConfig(t, runtimefake.New(runtimefake.Component{Name: agenttest.Component}), boxagent.Config{Captures: later})
			inner := fake.New(fake.Process{Process: p, Functions: []string{syncDeployment}})
			later.Captures = brokenRecords{Captures: inner, broken: broken}
			c := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})

			s, err := c.Capture(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetPlan(ctx, domain.CapturePlan{Targets: []domain.CaptureTarget{{Function: syncDeployment, Limit: 1}}}); err != nil {
				t.Fatal(err)
			}
			inner.Hit(p, syncDeployment, 21)
			taken := (<-s.Events()).Capture
			if err := s.Close(ctx); err != nil {
				t.Fatal(err)
			}

			list, unreadable, err := domain.SplitUnreadable(c.List(ctx))
			if err != nil || len(list) != 1 || list[0].ID != taken.ID {
				t.Fatalf("List = %+v, %v, want %s", list, err, taken.ID)
			}
			if len(unreadable) != 1 || unreadable[0].Kind != broken.Kind || unreadable[0].ID != broken.ID || unreadable[0].Path != broken.Path {
				t.Fatalf("unreadable = %+v, want %+v", unreadable, broken)
			}
			if got := unreadable[0].Err.Error(); !strings.Contains(got, broken.Err.Error()) || !strings.Contains(got, string(agenttest.Component)) {
				t.Errorf("reason = %q, want %q with the component", got, broken.Err)
			}
			restarted := agent.New(map[domain.ComponentName]boxagent.API{agenttest.Component: tr.wrap(t, a)})
			v, err := restarted.Open(ctx, taken.ID)
			if err != nil {
				t.Fatalf("Open = %v", err)
			}
			if err := v.Close(ctx); err != nil {
				t.Error(err)
			}
		})
	}
}
