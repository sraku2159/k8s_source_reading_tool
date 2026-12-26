package usecasetest_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	sourceeditsfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/sourceedits/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// brokenLaunchArgs は、起動の引数の変更を受け取れない port.LaunchArgs。
type brokenLaunchArgs struct{ port.LaunchArgs }

func (brokenLaunchArgs) SetArgChanges(context.Context, domain.ComponentName, domain.ArgChanges) error {
	return errDisk
}

// brokenStep は、手順 step の進み具合だけを配信できない port.EventPublisher。
type brokenStep struct {
	port.EventPublisher
	step usecase.Step
}

func (b brokenStep) Publish(ctx context.Context, kind domain.UIEventKind, data []byte) (domain.UIEventID, error) {
	var p usecase.ProgressEvent
	if kind == domain.UIEventClusterProgress && json.Unmarshal(data, &p) == nil && p.Step == b.step {
		return 0, errDisk
	}
	return b.EventPublisher.Publish(ctx, kind, data)
}

// TestRebuildThatCannotRestart は、ビルドのあとの再起動がどの手順で失敗しても、追跡の対象から外して知らせ、ビルドに使った
// 設定値は覚えたままにし、次の Rebuild で起動し直せることを確かめる。
func TestRebuildThatCannotRestart(t *testing.T) {
	for _, tt := range []struct {
		name string
		opts []option
		// breaks は、動いているクラスタの設定を、再起動が失敗するものに変える。
		breaks func(h *harness, cfg *usecase.ClusterConfig)
		// state は、失敗したあとの kube-controller-manager のプロセスの状態。
		state domain.ComponentState
		// anyErr は、エラーが errDisk ではないこと（フェイクの実行環境が作るエラー）。
		anyErr bool
	}{
		{
			name:   "the arguments cannot be set",
			breaks: func(_ *harness, cfg *usecase.ClusterConfig) { cfg.LaunchArgs = brokenLaunchArgs{cfg.LaunchArgs} },
			state:  domain.StateRunning,
		},
		{
			name: "the previous process cannot be stopped",
			breaks: func(_ *harness, cfg *usecase.ClusterConfig) {
				cfg.Processes = &switchedStop{ProcessSupervisor: cfg.Processes, broken: true}
			},
			state: domain.StateRunning,
		},
		{
			name: "the progress of the lease removal cannot be published",
			opts: []option{withLeases(leaseFunc(func() {}))},
			breaks: func(_ *harness, cfg *usecase.ClusterConfig) {
				cfg.Events = brokenStep{cfg.Events, usecase.StepRemoveLease}
			},
			state: domain.StateStopped,
		},
		{
			name: "the new process exits at once",
			breaks: func(h *harness, _ *usecase.ClusterConfig) {
				if err := h.runtime.ExitOnNextRelease(kcm); err != nil {
					h.t.Fatal(err)
				}
			},
			state:  domain.StateFailed,
			anyErr: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testContext(t)
			h := newHarness(t, tt.opts...)
			// 起動したあとで壊せるように、入れ替えられる実装を渡しておく。
			parts := newSwitchable(h)
			if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
				t.Fatalf("Start: %v", err)
			}
			changed := h.cluster.WatchTargets(ctx)
			broken := h.config
			tt.breaks(h, &broken)
			restore := parts.use(broken)
			steps := len(h.progress())

			settings := domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": "10"}}
			_, err := h.cluster.Rebuild(ctx, kcm, settings)
			if err == nil || (!tt.anyErr && !errors.Is(err, errDisk)) {
				t.Fatalf("Rebuild = %v, want the failure of the restart", err)
			}
			if p := h.processOf(kcm); p != (domain.Process{}) {
				t.Errorf("Targets still has %+v, want %s removed", p, kcm)
			}
			if got, want := len(h.cluster.Targets()), len(names())-1; got != want {
				t.Errorf("Targets has %d processes, want the other %d", got, want)
			}
			select {
			case <-changed:
			default:
				t.Error("watchers did not hear that the target was removed")
			}
			if st, err := h.runtime.State(ctx, kcm); err != nil || st != tt.state {
				t.Errorf("state of %s = %q, %v; want %q", kcm, st, err, tt.state)
			}
			if got := h.cluster.ComponentSettings(kcm); !maps.Equal(got.Flags, settings.Flags) {
				t.Errorf("ComponentSettings = %+v, want the settings of the last build %+v", got, settings)
			}
			last := h.progress()[steps:]
			if p := last[len(last)-1]; p.Step != usecase.StepStart || p.Target != string(kcm) || p.Status != usecase.StatusFailed {
				t.Errorf("the last progress event = %+v, want the failure of %s %s", p, usecase.StepStart, kcm)
			}

			restore()
			p, err := h.cluster.Rebuild(ctx, kcm, settings)
			if err != nil {
				t.Fatalf("Rebuild after the failure: %v", err)
			}
			if got := h.processOf(kcm); got != p {
				t.Errorf("Targets has %+v, want the new process %+v", got, p)
			}
			h.expectAll(ctx, domain.StateRunning)
		})
	}
}

// switchable は、起動したあとで差し替えられる実装を Cluster に渡すもの。
type switchable struct {
	args      switchedArgs
	processes switchedProcesses
	events    switchedEvents
}

type (
	switchedArgs      struct{ port.LaunchArgs }
	switchedProcesses struct{ port.ProcessSupervisor }
	switchedEvents    struct{ port.EventPublisher }
)

// newSwitchable は、h の Cluster を、差し替えられる実装を渡して作り直す。h.config は元の実装のままにする。
func newSwitchable(h *harness) *switchable {
	h.t.Helper()
	s := &switchable{}
	s.use(h.config)
	cfg := h.config
	cfg.LaunchArgs, cfg.Processes, cfg.Events = &s.args, &s.processes, &s.events
	var err error
	if h.cluster, err = usecase.NewCluster(cfg); err != nil {
		h.t.Fatalf("NewCluster: %v", err)
	}
	return s
}

// use は、cfg の実装に差し替え、前の実装に戻す関数を返す。Cluster の操作が動いていないときに呼ぶ。
func (s *switchable) use(cfg usecase.ClusterConfig) (restore func()) {
	args, processes, events := s.args, s.processes, s.events
	s.args.LaunchArgs, s.processes.ProcessSupervisor, s.events.EventPublisher = cfg.LaunchArgs, cfg.Processes, cfg.Events
	return func() { s.args, s.processes, s.events = args, processes, events }
}

// faultyEdits は、保存先の返すものを変える port.SourceEdits。
type faultyEdits struct {
	port.SourceEdits
	get    func(domain.EditVersion) domain.EditVersion
	export func([]domain.OverlayFile) ([]domain.OverlayFile, error)
}

func (b faultyEdits) Get(ctx context.Context, id domain.EditVersionID) (domain.EditVersion, error) {
	v, err := b.SourceEdits.Get(ctx, id)
	if err == nil && b.get != nil {
		v = b.get(v)
	}
	return v, err
}

func (b faultyEdits) Export(ctx context.Context, id domain.EditVersionID, dir string) ([]domain.OverlayFile, error) {
	files, err := b.SourceEdits.Export(ctx, id, dir)
	if err == nil && b.export != nil {
		return b.export(files)
	}
	return files, err
}

// TestRebuildEditedRejectsABrokenVersion は、保存先が壊れたバージョンを返したときや、バージョンを書き出せないときに、ビルドせず、
// ビルドの手順の失敗として知らせ、前のプロセスと Sources をそのまま残すことを確かめる。
func TestRebuildEditedRejectsABrokenVersion(t *testing.T) {
	for _, tt := range []struct {
		name  string
		edits faultyEdits
		write func(string, []byte) error
		want  error
	}{
		{
			name: "the content does not match the ID",
			edits: faultyEdits{get: func(v domain.EditVersion) domain.EditVersion {
				v.Files = []domain.EditedFile{{Path: kcmSource, Content: []byte("tampered")}}
				return v
			}},
			want: domain.ErrInvalidArgument,
		},
		{
			name: "another version",
			edits: faultyEdits{get: func(v domain.EditVersion) domain.EditVersion {
				v.Files = []domain.EditedFile{{Path: kcmSource, Content: []byte("another")}}
				v.ID = domain.NewEditVersionID(v.Source, v.Commit, v.Files)
				return v
			}},
			want: domain.ErrInvalidArgument,
		},
		{
			name:  "the files cannot be exported",
			edits: faultyEdits{export: func([]domain.OverlayFile) ([]domain.OverlayFile, error) { return nil, errDisk }},
			want:  errDisk,
		},
		{
			name: "a file is exported to a relative path",
			edits: faultyEdits{export: func(files []domain.OverlayFile) ([]domain.OverlayFile, error) {
				files = slices.Clone(files)
				files[0].File = "relative.go"
				return files, nil
			}},
			want: domain.ErrInvalidPath,
		},
		{
			name:  "the overlay cannot be written",
			write: func(string, []byte) error { return errDisk },
			want:  errDisk,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testContext(t)
			saved := &sourceeditsfake.Edits{}
			tt.edits.SourceEdits = saved
			h := newHarness(t, withEdits(tt.edits))
			if tt.write != nil {
				h.config.WriteFile = tt.write
				h.restartBackend()
			}
			src, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"})
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			id := saveKCMEdit(t, saved, src.Resolved.Commit)
			before, builds := h.processOf(kcm), h.observed.buildCount(kcm)

			if _, err := h.cluster.RebuildEdited(ctx, kcm, domain.Settings{}, id); !errors.Is(err, tt.want) {
				t.Errorf("RebuildEdited = %v, want %v", err, tt.want)
			}
			events := h.progress()
			if p := events[len(events)-1]; p.Step != usecase.StepBuild || p.Target != string(kcm) || p.Status != usecase.StatusFailed {
				t.Errorf("the last progress event = %+v, want the failure of %s %s", p, usecase.StepBuild, kcm)
			}
			if n := h.observed.buildCount(kcm); n != builds {
				t.Errorf("%s was built %d more times, want none", kcm, n-builds)
			}
			if after := h.processOf(kcm); after != before {
				t.Errorf("%s is %+v, want the previous process %+v", kcm, after, before)
			}
			if got := h.view(kcm).Build; got.Edit != "" || got.Overlay != "" {
				t.Errorf("Sources shows edit %q and overlay %q for %s, want none", got.Edit, got.Overlay, kcm)
			}
		})
	}
}

// TestStatusOfAFailureNobodyHeard は、状態の変化を受け取り始める（RelayStates）前の失敗を Status がどう返すかを確かめる。
// プロセスが失敗していれば、理由の分からない失敗を返す。まだ起動していないコンポーネントのビルドの失敗は、プロセスの失敗に
// しない。
func TestStatusOfAFailureNobodyHeard(t *testing.T) {
	failure := func(h *harness, ctx context.Context) *usecase.ProcessFailure {
		h.t.Helper()
		status, err := h.cluster.Status(ctx)
		if err != nil {
			h.t.Fatalf("Status: %v", err)
		}
		i := slices.IndexFunc(status, func(s usecase.ComponentStateEvent) bool { return s.Component == string(kcm) })
		if i < 0 || status[i].Process != string(domain.StateFailed) {
			h.t.Fatalf("Status = %+v, want %s to have failed", status, kcm)
		}
		return status[i].Failure
	}

	t.Run("the process exited", func(t *testing.T) {
		h, ctx := newHarness(t), testContext(t)
		if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if err := h.runtime.Exit(kcm, 2); err != nil {
			t.Fatal(err)
		}
		if f := failure(h, ctx); f == nil || *f != (usecase.ProcessFailure{}) {
			t.Errorf("failure = %+v, want one without a reason or an exit code", f)
		}
	})
	t.Run("the first build failed", func(t *testing.T) {
		h, ctx := newHarness(t, brokenComponent(kcm)), testContext(t)
		if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err == nil {
			t.Fatal("Start succeeded, want the build to fail")
		}
		if f := failure(h, ctx); f != nil {
			t.Errorf("failure = %+v, want none", f)
		}
	})
}

// stuckStop は、name のプロセスを止め終えられないことを、changes で知らせる port.ProcessSupervisor。
type stuckStop struct {
	port.ProcessSupervisor
	name    domain.ComponentName
	changes chan domain.StateChange
}

func (s stuckStop) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	if name == s.name {
		return domain.StateShuttingDown, nil
	}
	return s.ProcessSupervisor.State(ctx, name)
}

func (s stuckStop) States(context.Context) (<-chan domain.StateChange, error) { return s.changes, nil }

// TestStatusOfAnUnfinishedStop は、プロセスを止め終えられない理由を、ページを開き直しても読めるように Status が返すことを確かめる。
func TestStatusOfAnUnfinishedStop(t *testing.T) {
	h, ctx := newHarness(t), testContext(t)
	const why = "process 7 is traced by process 8 (dlv)"
	changes := make(chan domain.StateChange, 1)
	h.config.Processes = stuckStop{ProcessSupervisor: h.config.Processes, name: kcm, changes: changes}
	h.restartBackend()
	done, err := h.cluster.RelayStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changes <- domain.StateChange{Component: kcm, State: domain.StateShuttingDown, Reason: why}
	close(changes)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	status, err := h.cluster.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range status {
		want := ""
		if s.Component == string(kcm) {
			want = why
		}
		if s.Reason != want {
			t.Errorf("the reason of %s = %q, want %q", s.Component, s.Reason, want)
		}
	}
}

// TestClusterAnswersDuringOperations は、操作の途中でも待たずに答えるもの（Sources、Targets、Status など）を、操作と並んで
// 呼び続けられることを確かめる。同時の読み書きは -race が見つける。
func TestClusterAnswersDuringOperations(t *testing.T) {
	h := newHarness(t)
	ctx := testContext(t)
	stopRelay := h.relay(ctx)
	done := make(chan struct{})
	var readers sync.WaitGroup
	for _, read := range []func() error{
		func() error { h.cluster.Sources(); h.cluster.SelectedSources(); return nil },
		func() error { h.cluster.Targets(); h.cluster.LastStarted(); return nil },
		func() error { h.cluster.ComponentSettings(kcm); h.cluster.LastBuilt(kcm); return nil },
		func() error { _, err := h.cluster.Status(ctx); return err },
		func() error { _, _, err := h.cluster.RunningSources(ctx); return err },
		func() error {
			watching, cancel := context.WithCancel(ctx)
			changed := h.cluster.WatchTargets(watching)
			cancel()
			for range changed {
			}
			return nil
		},
	} {
		readers.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				if err := read(); err != nil {
					t.Errorf("read during an operation: %v", err)
					return
				}
			}
		})
	}
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Errorf("Start: %v", err)
	}
	for _, syncs := range []string{"5", "10"} {
		if _, err := h.cluster.Rebuild(ctx, kcm, domain.Settings{Flags: map[string]string{"concurrent-deployment-syncs": syncs}}); err != nil {
			t.Errorf("Rebuild: %v", err)
		}
	}
	if err := h.cluster.Stop(ctx); err != nil {
		t.Errorf("Stop: %v", err)
	}
	close(done)
	readers.Wait()
	if err := stopRelay(); err != nil {
		t.Errorf("relay: %v", err)
	}
}

// unstoppable は、name のプロセスだけを止め終えられない port.ProcessSupervisor。
type unstoppable struct {
	port.ProcessSupervisor
	name domain.ComponentName
}

func (u unstoppable) Stop(ctx context.Context, name domain.ComponentName) error {
	if name == u.name {
		return errDisk
	}
	return u.ProcessSupervisor.Stop(ctx, name)
}

// TestStopGoesOnPastAComponentThatCannotStop は、止め終えられないコンポーネントがあっても、残りをすべて止め、止め終えられなかった
// もののエラーを返すことを確かめる。
func TestStopGoesOnPastAComponentThatCannotStop(t *testing.T) {
	ctx := testContext(t)
	h := newHarness(t)
	parts := newSwitchable(h)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	broken := h.config
	broken.Processes = unstoppable{ProcessSupervisor: h.config.Processes, name: kcm}
	restore := parts.use(broken)
	if err := h.cluster.Stop(ctx); !errors.Is(err, errDisk) {
		t.Fatalf("Stop = %v, want the failure of %s", err, kcm)
	}
	for _, name := range names() {
		want := domain.StateStopped
		if name == kcm {
			want = domain.StateRunning
		}
		if got, err := h.runtime.State(ctx, name); err != nil || got != want {
			t.Errorf("%s is %v (%v), want %v", name, got, err, want)
		}
	}
	restore()
	if err := h.cluster.Stop(ctx); err != nil {
		t.Errorf("Stop again: %v", err)
	}
	h.expectAll(ctx, domain.StateStopped)
	if _, err := h.start(ctx, domain.SourceSpec{Location: upstream, Ref: "master"}); err != nil {
		t.Fatalf("Start again: %v", err)
	}
	h.expectAll(ctx, domain.StateRunning)
}
