//go:build linux

package process_test

import (
	"context"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentruntime/process"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// busyPort は、1回目の起動し直しのあいだだけ、コンポーネントのポートをほかのものがふさぐ usecase.ComponentRestarter。
type busyPort struct {
	*process.Runtime
	addr     string
	attempts int
	started  chan domain.Process
}

func (b *busyPort) RestartFailed(ctx context.Context, name domain.ComponentName) (domain.Process, bool, error) {
	b.attempts++
	if b.attempts == 1 {
		ln, err := net.Listen("tcp", b.addr)
		if err != nil {
			return domain.Process{}, false, err
		}
		defer ln.Close()
	}
	p, err := b.Start(ctx, name)
	if err == nil {
		b.started <- p
	}
	return p, err == nil, err
}

func (*busyPort) Targets() []usecase.Target { return nil }

// 本物のプロセスがリーダーを失って終わり、起動し直しの1回目だけ、ポートがふさがっていて失敗しても、試し直して起動する。
func TestLeaderLossRetriesWhileThePortIsBusy(t *testing.T) {
	ctx := testContext(t)
	def := definition(t, good)
	def.LeaderElection = &domain.LeaderElection{Lease: domain.LeaseRef{Namespace: "kube-system", Name: "alpha"}, LostLog: "leaderelection lost", LostExitCodes: []int{1}}
	r := newRuntime(t, process.Config{}, def)
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
	old, err := r.Start(ctx, good)
	must(t, err, "Start")

	catalog, err := catalogfake.New(def)
	must(t, err, "catalog")
	restarter := &busyPort{Runtime: r, addr: strings.TrimPrefix(def.Args[0], "--listen="), started: make(chan domain.Process, 1)}
	failures := make(chan error, 10)
	loss, err := usecase.NewLeaderLoss(usecase.LeaderLossConfig{
		Catalog: catalog, Processes: r, Logs: r, Restarter: restarter, Targets: restarter,
		RestartRetryWait: 10 * time.Millisecond, OnError: func(err error) { failures <- err },
	})
	must(t, err, "NewLeaderLoss")
	watching, cancel := context.WithCancel(ctx)
	done, err := loss.Watch(watching)
	must(t, err, "Watch")
	defer func() {
		cancel()
		<-done
	}()

	must(t, syscall.Kill(old.PID, syscall.SIGUSR1), "make the process lose leadership")
	select {
	case p := <-restarter.started:
		if p.PID == old.PID {
			t.Errorf("restarted as the same process %d", p.PID)
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("the component was not restarted (failures: %d)", len(failures))
	}
	if err := <-failures; !strings.Contains(err.Error(), "exited before it became ready") {
		t.Errorf("failure of the first attempt = %v, want the busy port to end the process", err)
	}
	if st, err := r.State(ctx, good); err != nil || st != domain.StateRunning {
		t.Errorf("state = %q, %v, want %q", st, err, domain.StateRunning)
	}
}

// 自分で終わったコンポーネントを止めても、状態は failed のまま変わらない。usecase.Cluster は、利用者が止めたことを状態からは
// 見分けられないので、起動して止めていないものだけを起動し直す（Cluster.RestartFailed）。
func TestStopKeepsTheFailedState(t *testing.T) {
	ctx := testContext(t)
	r := newRuntime(t, process.Config{}, definition(t, good))
	must(t, r.Build(ctx, good, plan(good, goodSource(t)), domain.Settings{}), "Build")
	p, err := r.Start(ctx, good)
	must(t, err, "Start")
	changes, err := r.States(ctx)
	must(t, err, "States")
	must(t, syscall.Kill(p.PID, syscall.SIGUSR1), "end the process")
	waitChange(t, changes, func(c domain.StateChange) bool { return c.State == domain.StateFailed })
	must(t, r.Stop(ctx, good), "Stop")
	if st, err := r.State(ctx, good); err != nil || st != domain.StateFailed {
		t.Errorf("state after Stop = %q, %v, want %q", st, err, domain.StateFailed)
	}
}
