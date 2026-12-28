package usecasetest_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/builtin"
	catalogfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/componentcatalog/fake"
	leaseremoverfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/leaseremover/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// 終了コード1の前に出す、kube-controller-manager がリーダーを失ったときのログ（v1.36 の klog の形）。
const kcmLostLine = `E1213 10:00:00.000000       1 leaderelection.go:430] "Leaderelection lost"`

// restartRecorder は usecase.RestartListener を満たし、伝えられた起動し直しを記録する。
type restartRecorder struct {
	mu    sync.Mutex
	marks []domain.RestartMark
	got   []usecase.Target
}

func (r *restartRecorder) Restarted(_ context.Context, target usecase.Target, mark domain.RestartMark) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.marks = append(r.marks, mark)
	r.got = append(r.got, target)
	return nil
}

func (r *restartRecorder) calls() ([]domain.RestartMark, []usecase.Target) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.RestartMark(nil), r.marks...), append([]usecase.Target(nil), r.got...)
}

// errorRecorder は OnError に渡されたエラーを記録する。
type errorRecorder struct {
	mu   sync.Mutex
	errs []error
}

func (e *errorRecorder) add(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.errs = append(e.errs, err)
}

func (e *errorRecorder) all() []error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]error(nil), e.errs...)
}

// leaderLossHarness は、起動したクラスタと、それを見張る LeaderLoss。
type leaderLossHarness struct {
	*harness
	leases   *leaseremoverfake.Remover
	restarts *restartRecorder
	errs     *errorRecorder
	finished <-chan struct{}
}

// leaderLossOption は、newLeaderLossHarness が組み立てた設定を、LeaderLoss を作る前に変える。
type leaderLossOption func(h *harness, cfg *usecase.LeaderLossConfig)

func newLeaderLossHarness(t *testing.T, ctx context.Context, cfg usecase.LeaderLossConfig, opts ...leaderLossOption) *leaderLossHarness {
	t.Helper()
	leases := leaseremoverfake.New()
	h := newHarness(t, withLeases(leases))
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	catalog, err := catalogfake.New(controlPlane...)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	lh := &leaderLossHarness{harness: h, leases: leases, restarts: &restartRecorder{}, errs: &errorRecorder{}}
	cfg.Catalog, cfg.Processes, cfg.Logs = catalog, h.runtime, h.runtime
	cfg.Restarter, cfg.Targets, cfg.Tracing, cfg.OnError = h.cluster, h.cluster, lh.restarts, lh.errs.add
	for _, opt := range opts {
		opt(h, &cfg)
	}
	ll, err := usecase.NewLeaderLoss(cfg)
	if err != nil {
		t.Fatalf("NewLeaderLoss: %v", err)
	}
	watchCtx, cancel := context.WithCancel(ctx)
	lh.finished, err = ll.Watch(watchCtx)
	if err != nil {
		cancel()
		t.Fatalf("Watch: %v", err)
	}
	t.Cleanup(func() {
		cancel()
		<-lh.finished
	})
	return lh
}

// waitNewProcess は、name の追跡の対象が old と違うプロセスになるまで待ち、そのプロセスを返す。
func (h *leaderLossHarness) waitNewProcess(name domain.ComponentName, old domain.Process) domain.Process {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if p := processOf(h.cluster.Targets(), name); p != (domain.Process{}) && p != old {
			if st, err := h.runtime.State(context.Background(), name); err == nil && st == domain.StateRunning {
				return p
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("%s was not restarted (target %+v)", name, processOf(h.cluster.Targets(), name))
	return domain.Process{}
}

// expectNotRestarted は、待ちの時間を十分に過ぎても name が終わったままで、起動し直さなかったことを確かめる。
func (h *leaderLossHarness) expectNotRestarted(name domain.ComponentName) {
	h.t.Helper()
	time.Sleep(200 * time.Millisecond)
	if st, err := h.runtime.State(context.Background(), name); err != nil || st != domain.StateFailed {
		h.t.Errorf("state of %s = %v (%v), want it to stay failed", name, st, err)
	}
	if marks, _ := h.restarts.calls(); len(marks) != 0 {
		h.t.Errorf("restart marks = %+v, want none", marks)
	}
}

// TestLeaderLossRestartsAndMarks は、リーダーを失って終わったコンポーネントを、Lease を消して起動し直し、
// 新しいプロセスとマークを記録に伝えることを確かめる（#124、0005 の案C）。
func TestLeaderLossRestartsAndMarks(t *testing.T) {
	ctx := testContext(t)
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{})
	old := processOf(h.cluster.Targets(), kcm)
	h.leases.Put(ctx, kcmLease)

	before := time.Now()
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	p := h.waitNewProcess(kcm, old)

	if h.leases.Exists(ctx, kcmLease) {
		t.Errorf("the lease of %s still exists after the restart", kcm)
	}
	deadline := time.Now().Add(10 * time.Second)
	var marks []domain.RestartMark
	var targets []usecase.Target
	for len(marks) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		marks, targets = h.restarts.calls()
	}
	if len(marks) != 1 {
		t.Fatalf("restart marks = %+v, want one", marks)
	}
	if m := marks[0]; m.Component != kcm || m.Reason != domain.RestartLeaderLost || m.At.Before(before) {
		t.Errorf("mark = %+v, want %s %s at or after %v", m, kcm, domain.RestartLeaderLost, before)
	}
	if targets[0].Process != p {
		t.Errorf("target passed to the trace = %+v, want the new process %+v", targets[0].Process, p)
	}
	if errs := h.errs.all(); len(errs) != 0 {
		t.Errorf("errors = %v, want none", errs)
	}
}

// redefinedCatalog は、kcm の LostLog と LostExitCodes だけを、テストの途中で替えられるカタログ。
type redefinedCatalog struct {
	port.ComponentCatalog
	lostLog       atomic.Value
	lostExitCodes atomic.Value
}

func (c *redefinedCatalog) Get(ctx context.Context, name domain.ComponentName) (domain.ComponentDefinition, error) {
	def, err := c.ComponentCatalog.Get(ctx, name)
	if s, ok := c.lostLog.Load().(string); ok && name == kcm && err == nil {
		le := *def.LeaderElection
		le.LostLog = s
		def.LeaderElection = &le
	}
	if codes, ok := c.lostExitCodes.Load().([]int); ok && name == kcm && err == nil {
		le := *def.LeaderElection
		le.LostExitCodes = codes
		def.LeaderElection = &le
	}
	return def, err
}

// TestLeaderLossReadsTheDefinitionAtEveryStart は、定義の LostLog が変わったら、次の起動から新しい文で見分けることを
// 確かめる（外の定義の読み直し、#828）。
func TestLeaderLossReadsTheDefinitionAtEveryStart(t *testing.T) {
	ctx := testContext(t)
	var catalog *redefinedCatalog
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(_ *harness, cfg *usecase.LeaderLossConfig) {
		catalog = &redefinedCatalog{ComponentCatalog: cfg.Catalog}
		cfg.Catalog = catalog
	})
	catalog.lostLog.Store("gave up the lock")
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	second := h.waitNewProcess(kcm, old)
	if err := h.runtime.Exit(kcm, 1, "E1222 kube-controller-manager gave up the lock"); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, second)
}

// TestLeaderLossReadsTheExitCodesAtEveryStart は、定義の LostExitCodes が変わったら、次の起動から新しい終了コードで見分ける
// ことを確かめる。
func TestLeaderLossReadsTheExitCodesAtEveryStart(t *testing.T) {
	ctx := testContext(t)
	var catalog *redefinedCatalog
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(_ *harness, cfg *usecase.LeaderLossConfig) {
		catalog = &redefinedCatalog{ComponentCatalog: cfg.Catalog}
		cfg.Catalog = catalog
	})
	catalog.lostExitCodes.Store([]int{7})
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	second := h.waitNewProcess(kcm, old)
	if err := h.runtime.Exit(kcm, 7, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, second)
}

// loadedCatalog は、kcm の LeaderElection だけを、読み込んだ定義のものに替えるカタログ。
type loadedCatalog struct {
	port.ComponentCatalog
	leaderElection *domain.LeaderElection
}

func (c loadedCatalog) replace(def domain.ComponentDefinition) domain.ComponentDefinition {
	if def.Name == kcm {
		def.LeaderElection = c.leaderElection
	}
	return def
}

func (c loadedCatalog) List(ctx context.Context) ([]domain.ComponentDefinition, error) {
	defs, err := c.ComponentCatalog.List(ctx)
	for i, d := range defs {
		defs[i] = c.replace(d)
	}
	return defs, err
}

func (c loadedCatalog) Get(ctx context.Context, name domain.ComponentName) (domain.ComponentDefinition, error) {
	def, err := c.ComponentCatalog.Get(ctx, name)
	return c.replace(def), err
}

// TestLeaderLossWithADefinitionWithoutExitCodes は、終了コードを書いていない外の定義でも、終了コード1か255で終わったら
// 起動し直し、ほかの終了コードでは起動し直さないことを確かめる。
func TestLeaderLossWithADefinitionWithoutExitCodes(t *testing.T) {
	defs, err := builtin.Load([]byte(`components:
  - name: kube-controller-manager
    leaderElection:
      lease: {namespace: kube-system, name: kube-controller-manager}
      lostLog: leaderelection lost
`))
	if err != nil {
		t.Fatal(err)
	}
	for code, restarted := range map[int]bool{1: true, 255: true, 2: false} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			ctx := testContext(t)
			h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(_ *harness, cfg *usecase.LeaderLossConfig) {
				cfg.Catalog = loadedCatalog{cfg.Catalog, defs[0].LeaderElection}
			})
			old := processOf(h.cluster.Targets(), kcm)
			if err := h.runtime.Exit(kcm, code, kcmLostLine); err != nil {
				t.Fatalf("Exit: %v", err)
			}
			if restarted {
				h.waitNewProcess(kcm, old)
			} else {
				h.expectNotRestarted(kcm)
			}
		})
	}
}

// TestLeaderLossIgnoresOtherExits は、リーダーを失ったと見分けられない終わり方では起動し直さないことを確かめる。
func TestLeaderLossIgnoresOtherExits(t *testing.T) {
	cases := []struct {
		name      string
		component domain.ComponentName
		code      int
		lines     []string
	}{
		{"exit code 1 without the log", kcm, 1, []string{"panic: something else"}},
		{"another exit code with the log", kcm, 2, []string{kcmLostLine}},
		{"a component without leader election", etcd, 1, []string{kcmLostLine}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{})
			if err := h.runtime.Exit(tc.component, tc.code, tc.lines...); err != nil {
				t.Fatalf("Exit: %v", err)
			}
			h.expectNotRestarted(tc.component)
		})
	}
}

// TestLeaderLossIgnoresLogOfAnEarlierRun は、前のプロセスが出したリーダーを失ったログを、起動し直したあとの
// プロセスの終わり方の見分けに使わないことを確かめる。
func TestLeaderLossIgnoresLogOfAnEarlierRun(t *testing.T) {
	ctx := testContext(t)
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{})
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, old)

	if err := h.runtime.Exit(kcm, 1, "panic: something else"); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if st, err := h.runtime.State(ctx, kcm); err != nil || st != domain.StateFailed {
		t.Errorf("state of %s = %v (%v), want it to stay failed", kcm, st, err)
	}
	if marks, _ := h.restarts.calls(); len(marks) != 1 {
		t.Errorf("restart marks = %+v, want only the first one", marks)
	}
}

// TestLeaderLossStopsAtTheRestartLimit は、上限まで起動し直したら、それ以上は起動し直さずに OnError で
// ErrRestartLimit を知らせることを確かめる。
func TestLeaderLossStopsAtTheRestartLimit(t *testing.T) {
	ctx := testContext(t)
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{RestartLimit: 1, RestartWindow: time.Hour})
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, old)

	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for len(h.errs.all()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	errs := h.errs.all()
	if len(errs) != 1 || !errors.Is(errs[0], usecase.ErrRestartLimit) {
		t.Fatalf("errors = %v, want one ErrRestartLimit", errs)
	}
	if st, err := h.runtime.State(ctx, kcm); err != nil || st != domain.StateFailed {
		t.Errorf("state of %s = %v (%v), want it to stay failed", kcm, st, err)
	}
}

// delayedLogs は port.LogSource を満たし、行を delay だけ遅らせて流す（エージェントとのストリームを求め直すあいだ、
// ログが状態の変化より遅れて届く場合）。
type delayedLogs struct {
	port.LogSource
	delay time.Duration
}

func (d delayedLogs) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	in, err := d.LogSource.Logs(ctx, name, kind)
	if err != nil {
		return nil, err
	}
	out := make(chan domain.LogLine)
	go func() {
		defer close(out)
		for line := range in {
			select {
			case <-time.After(d.delay):
			case <-ctx.Done():
				return
			}
			select {
			case out <- line:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// TestLeaderLossWaitsForALateLog は、リーダーを失ったログの行が、終わった知らせよりずっと遅れて届いても、
// 起動し直すことを確かめる（#619: ストリームを求め直すあいだにログが遅れる場合）。
func TestLeaderLossWaitsForALateLog(t *testing.T) {
	ctx := testContext(t)
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(h *harness, cfg *usecase.LeaderLossConfig) {
		cfg.Logs = delayedLogs{LogSource: h.runtime, delay: 300 * time.Millisecond}
	})
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, old)
	if errs := h.errs.all(); len(errs) != 0 {
		t.Errorf("errors = %v, want none", errs)
	}
}

// startFirst は usecase.ComponentRestarter を満たし、最初の起動し直しの前に、クラスタ全体を起動する
// （起動し直しがロックを待つあいだに、クラスタの起動が先にロックを取った場合）。
type startFirst struct {
	cluster *usecase.Cluster
	start   func() error
	once    sync.Once
	err     error
}

func (s *startFirst) RestartFailed(ctx context.Context, name domain.ComponentName) (domain.Process, bool, error) {
	s.once.Do(func() { s.err = s.start() })
	if s.err != nil {
		return domain.Process{}, false, s.err
	}
	return s.cluster.RestartFailed(ctx, name)
}

// TestLeaderLossLeavesAComponentStartedByAnotherOperation は、起動し直す前にほかの操作がもう起動していれば、
// 動いているプロセスを止めず、マークも残さず、起動し直しの上限にも数えないことを確かめる（#619）。
func TestLeaderLossLeavesAComponentStartedByAnotherOperation(t *testing.T) {
	ctx := testContext(t)
	var first *startFirst
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{RestartLimit: 1, RestartWindow: time.Hour}, func(h *harness, cfg *usecase.LeaderLossConfig) {
		first = &startFirst{cluster: h.cluster, start: func() error {
			_, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
			return err
		}}
		cfg.Restarter = first
	})
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	started := h.waitNewProcess(kcm, old)
	time.Sleep(200 * time.Millisecond)
	if got := processOf(h.cluster.Targets(), kcm); got != started {
		t.Errorf("target of %s = %+v, want the process the cluster start started %+v", kcm, got, started)
	}
	if marks, _ := h.restarts.calls(); len(marks) != 0 {
		t.Errorf("restart marks = %+v, want none", marks)
	}

	// 上限（1回）に数えていないので、次にリーダーを失ったときは起動し直す。
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, started)
	if errs := h.errs.all(); len(errs) != 0 {
		t.Errorf("errors = %v, want none", errs)
	}
}

// waitErrors は、OnError に渡ったエラーが n 個になるまで待つ。
func (h *leaderLossHarness) waitErrors(n int) []error {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if errs := h.errs.all(); len(errs) >= n {
			return errs
		}
	}
	h.t.Fatalf("errors = %v, want %d of them", h.errs.all(), n)
	return nil
}

// 起動し直したプロセスが、準備ができる前に終わっても（ポートがまだ空いていないなど）、少し待って試し直し、マークを1つ残す。待っている
// あいだは、もう一度試す時刻を失敗と一緒に返す。
func TestLeaderLossRetriesAFailedRestart(t *testing.T) {
	ctx := testContext(t)
	var retryAt, told time.Time
	h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{RestartRetryWait: 200 * time.Millisecond}, func(h *harness, cfg *usecase.LeaderLossConfig) {
		cfg.OnRetry = func(ctx context.Context, name domain.ComponentName, at time.Time) {
			retryAt = at
			if err := h.cluster.NoteRestartRetry(ctx, name, at); err != nil {
				t.Errorf("NoteRestartRetry: %v", err)
			}
			states, err := h.cluster.Status(ctx)
			if err != nil {
				t.Errorf("Status: %v", err)
			}
			for _, s := range states {
				if s.Component == string(name) && s.Failure != nil {
					told = s.Failure.RetryAt
				}
			}
		}
	})
	old := processOf(h.cluster.Targets(), kcm)
	if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
		t.Fatal(err)
	}
	if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
		t.Fatalf("Exit: %v", err)
	}
	h.waitNewProcess(kcm, old)
	if errs := h.errs.all(); len(errs) != 1 {
		t.Errorf("errors = %v, want the one failed attempt", errs)
	}
	if retryAt.IsZero() || !told.Equal(retryAt) {
		t.Errorf("Status said the restart is tried again at %v, want %v", told, retryAt)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if marks, _ := h.restarts.calls(); len(marks) == 1 {
			return
		}
	}
	marks, _ := h.restarts.calls()
	t.Errorf("restart marks = %+v, want one", marks)
}

// failingRestarter は、いつも失敗する usecase.ComponentRestarter。
type failingRestarter struct {
	err   error
	calls atomic.Int32
}

func (r *failingRestarter) RestartFailed(context.Context, domain.ComponentName) (domain.Process, bool, error) {
	r.calls.Add(1)
	return domain.Process{}, false, r.err
}

// 起動し直しに失敗し続けたら、上限の回数でやめる。試し直しても直らない失敗では、試し直さない。
func TestLeaderLossGivesUpRestarting(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int32
	}{
		{"keeps failing", errors.New("exited before it became ready"), 3},
		{"the last build is from another source", fmt.Errorf("start the cluster again: %w", domain.ErrConflict), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testContext(t)
			restarter := &failingRestarter{err: tt.err}
			h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{RestartRetryWait: time.Millisecond}, func(_ *harness, cfg *usecase.LeaderLossConfig) {
				cfg.Restarter = restarter
			})
			if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
				t.Fatalf("Exit: %v", err)
			}
			h.waitErrors(int(tt.want))
			h.expectNotRestarted(kcm)
			if got := restarter.calls.Load(); got != tt.want {
				t.Errorf("tried %d times, want %d", got, tt.want)
			}
		})
	}
}

// リーダーを失って終わったコンポーネントを起動し直す前に、利用者がクラスタを止めたら、起動しない。終わったままのコンポーネントを
// 止めても状態は変わらないので、状態だけでは見分けられない。
func TestLeaderLossLeavesAStoppedCluster(t *testing.T) {
	stop := func(h *harness) {
		if err := h.cluster.Stop(context.Background()); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}
	t.Run("stopped while the restart waited", func(t *testing.T) {
		ctx := testContext(t)
		h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(h *harness, cfg *usecase.LeaderLossConfig) {
			cfg.Restarter = &startFirst{cluster: h.cluster, start: func() error { stop(h); return nil }}
		})
		if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
			t.Fatalf("Exit: %v", err)
		}
		h.expectNotRestarted(kcm)
	})
	t.Run("stopped before the late log", func(t *testing.T) {
		ctx := testContext(t)
		h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(h *harness, cfg *usecase.LeaderLossConfig) {
			cfg.Logs = delayedLogs{LogSource: h.runtime, delay: 100 * time.Millisecond}
		})
		if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
			t.Fatalf("Exit: %v", err)
		}
		stop(h.harness)
		time.Sleep(200 * time.Millisecond)
		h.expectNotRestarted(kcm)
	})
	t.Run("stopped before the retry", func(t *testing.T) {
		ctx := testContext(t)
		h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{RestartRetryWait: 100 * time.Millisecond})
		if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
			t.Fatal(err)
		}
		if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
			t.Fatalf("Exit: %v", err)
		}
		h.waitErrors(1)
		stop(h.harness)
		h.expectNotRestarted(kcm)
	})
}

// cleaningRestarter は、取り消されるまで起動し直しを続け、後始末をしてから戻る usecase.ComponentRestarter。
type cleaningRestarter struct {
	entered, cleaning, cleaned chan struct{}
}

func (r cleaningRestarter) RestartFailed(ctx context.Context, _ domain.ComponentName) (domain.Process, bool, error) {
	close(r.entered)
	<-ctx.Done()
	close(r.cleaning)
	<-r.cleaned
	return domain.Process{}, false, ctx.Err()
}

// closedStates は、closing を閉じると、States のチャネルも閉じる port.ProcessSupervisor。
type closedStates struct {
	port.ProcessSupervisor
	closing chan struct{}
}

func (s closedStates) States(ctx context.Context) (<-chan domain.StateChange, error) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		<-s.closing
		cancel()
	}()
	return s.ProcessSupervisor.States(ctx)
}

// 見張りは、起動し直しの途中に終わるとき、起動し直しが後始末（待たせたままのプロセスを止める）を終えるのを待ってから、終わったと
// 知らせる。先に知らせると、後始末の途中でバックエンドが終わる。
func TestLeaderLossWaitsForTheRestartToCleanUp(t *testing.T) {
	for _, tt := range []struct {
		name string
		end  func(cancel func(), closing chan struct{})
	}{
		{"canceled", func(cancel func(), _ chan struct{}) { cancel() }},
		{"the states ended", func(_ func(), closing chan struct{}) { close(closing) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			r := cleaningRestarter{make(chan struct{}), make(chan struct{}), make(chan struct{})}
			closing := make(chan struct{})
			h := newLeaderLossHarness(t, ctx, usecase.LeaderLossConfig{}, func(_ *harness, cfg *usecase.LeaderLossConfig) {
				cfg.Restarter = r
				cfg.Processes = closedStates{ProcessSupervisor: cfg.Processes, closing: closing}
			})
			if err := h.runtime.Exit(kcm, 1, kcmLostLine); err != nil {
				t.Fatal(err)
			}
			<-r.entered
			tt.end(cancel, closing)
			<-r.cleaning
			select {
			case <-h.finished:
				t.Error("the watch finished while the restart was still cleaning up")
			case <-time.After(50 * time.Millisecond):
			}
			close(r.cleaned)
			select {
			case <-h.finished:
			case <-time.After(10 * time.Second):
				t.Error("the watch did not finish after the restart")
			}
		})
	}
}
