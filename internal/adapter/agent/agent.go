// Package agent は、Box ごとに1つ置くエージェントの操作（docs/decisions/0006-runtime-topology.md の「決めたこと」の2と3）。
//
// エージェントは、Box に置いたコンポーネントのビルド、起動、停止、ログ、データの初期化と、追跡のアタッチ（eBPF の記録、
// Delve のブレークポイント）を持つ。操作は API にまとめ、Box の中では Agent が満たし、バックエンドでは通信のクライアントが
// 満たす。バックエンドの側の port の実装のうち、プロセスにアタッチするものとスナップショットを扱うものは、使う操作だけを受け取る
// （tracer/agent は TraceAPI、debugger/agent は DebugAPI など）。起動とビルドを扱う componentruntime/agent は API を受け取る。
//
// 追跡のアタッチはエージェントの中にセッションとして持ち、ID で指す。ネットワークを越えて、アタッチしたものを指すため。
// 追跡のイベントとブレークポイントで止まった通知は、アタッチした Tracer、Debugger のチャネルをそのまま流す。読み手が
// 遅れたときに捨てた数（domain.TracerEvent の Lost）は Tracer が数えるので、エージェントと通信は捨てずに、読み手の速さに
// 合わせて流す。
//
// スナップショット（0011）は、止める、ダンプを取る、動かすを SnapshotAPI に分け、Box をまたいでそろえるのはバックエンドが行う。
// 詳しく記録する関数のスナップショット（0019 の案G）は CaptureAPI に分け、アタッチは追跡と同じく ID で指す。スナップショットを開いたものは、
// スナップショットの開いたダンプと同じ操作で読む。
//
// 通信（0010 の Connect と mTLS）は agentrpc にある。この package は通信を持たない。
package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// TraceID は、エージェントの中の追跡のアタッチ（port.TraceSession）を指す。
type TraceID string

// DebugID は、エージェントの中のデバッガのアタッチ（port.DebugSession）を指す。
type DebugID string

// API はエージェントの操作。
//
// ビルドと起動の操作（port.ComponentRuntime）は、Box に置いたコンポーネントだけを受け付け、ほかの名前には
// domain.ErrNotFound を返す。States は Box に置いたコンポーネントの変化だけを流す。
//
// 追跡のアタッチは、エージェントが Start か Restart で起動し、まだ止めていないプロセスにだけできる。ほかの
// プロセス（エージェント自身など）には domain.ErrNotFound を返す。知らない ID（外したものを含む）にも
// domain.ErrNotFound を返す。
type API interface {
	port.ComponentRuntime

	// InstallBuild、MarkBuildRunning、MarkBuildFailed は、ほかの Box（ビルドの Box）でのビルドを、コンポーネントの
	// ビルドとして記録する（BuildInstaller）。
	InstallBuild(ctx context.Context, name domain.ComponentName, binary string, settings domain.Settings) error
	MarkBuildRunning(ctx context.Context, name domain.ComponentName) error
	MarkBuildFailed(ctx context.Context, name domain.ComponentName, reason string) error

	// TraceAPI は、Box の中のプロセスの追跡（eBPF の記録）。
	TraceAPI
	// DebugAPI は、Box の中のプロセスのデバッガ（Delve のブレークポイント）。
	DebugAPI
	// SnapshotAPI は、スナップショットのダンプを Box の中で取り、開く操作（docs/decisions/0011-snapshot-storage.md）。
	SnapshotAPI
	// CaptureAPI は、詳しく記録する関数のスナップショットを Box の中で取り、開く操作（docs/decisions/0019-detailed-functions.md）。
	CaptureAPI
	// NetAPI は、Box の network namespace での接続の観測（docs/decisions/0030-service-access-events.md）。
	NetAPI

	// ReleaseAttachments は、エージェントが付けて、まだ外していないものをすべて外す（追跡、デバッガ、接続の観測、スナップショットを
	// 取る仕組み）。止まっていたプロセスは動き出す。開いているダンプも閉じる。強制終了したバックエンドは外さずにいなくなるので、
	// 次のバックエンドが、始まったときに1回呼ぶ（docs/decisions/0018-box-restart.md）。前に返した ID は、どれも知らない ID になる。
	//
	// 外すのは、このエージェントが付けたものだけ。利用者が自分で動かした Delve などには触らない。
	ReleaseAttachments(ctx context.Context) error
}

// TraceAPI は、Box の中のプロセスの追跡の操作。アタッチできるプロセスと、知らない ID の扱いは API と同じ。
type TraceAPI interface {
	// AttachTrace は p に追跡をアタッチし、その ID を返す。
	AttachTrace(ctx context.Context, p domain.Process) (TraceID, error)
	// SetProbes は port.TraceSession.SetProbes。
	SetProbes(ctx context.Context, id TraceID, probes []domain.Probe) ([]domain.RejectedProbe, error)
	// TraceEvents は port.TraceSession.Events のチャネルを返す。チャネルは DetachTrace で閉じる。
	// 通信の実装は、ctx が終わるか接続が切れたら自分の側のチャネルを閉じてよく、読み手はもう一度呼んで続きを読む。そのとき、送る途中の
	// ものは失われていることがあるので、最後まで届いていないことを Feed.Cut で返す。
	// アタッチの側のチャネルがもう閉じていて、残りもなければ、通信の実装は domain.ErrNotFound を返す（続きがないことを知らせる）。
	// 読まなかったイベントはアタッチの中に残り、溜めきれない分は Tracer が Lost で知らせる。
	TraceEvents(ctx context.Context, id TraceID) (Feed[domain.TracerEvent], error)
	// DetachTrace は port.TraceSession.Detach をして、ID を忘れる。
	DetachTrace(ctx context.Context, id TraceID) error
}

// DebugAPI は、Box の中のプロセスのデバッガの操作。アタッチできるプロセスと、知らない ID の扱いは API と同じ。
type DebugAPI interface {
	// AttachDebug は p にデバッガをアタッチし、その ID を返す。
	AttachDebug(ctx context.Context, p domain.Process) (DebugID, error)
	// SetBreakpoint、ClearBreakpoint、Stack、LoadValue、Continue は port.DebugSession の同じ名前の操作。
	SetBreakpoint(ctx context.Context, id DebugID, loc domain.Location) (domain.Breakpoint, error)
	ClearBreakpoint(ctx context.Context, id DebugID, bp domain.BreakpointID) error
	Stack(ctx context.Context, id DebugID, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error)
	LoadValue(ctx context.Context, id DebugID, ref domain.ValueRef) (domain.Value, error)
	Continue(ctx context.Context, id DebugID) error
	// Stopped は port.DebugSession.Stopped のチャネルを返す。チャネルは DetachDebug で閉じる。ctx は TraceEvents と同じ。
	Stopped(ctx context.Context, id DebugID) (Feed[domain.StopEvent], error)
	// DetachDebug は port.DebugSession.Detach をして、ID を忘れる。
	DetachDebug(ctx context.Context, id DebugID) error
}

// Config は Agent の設定。
type Config struct {
	// Components は、この Box に置いたコンポーネント。空なら、コンポーネントを置かない Box（バックエンドの Box）の
	// エージェントで、どのコンポーネントの操作にも domain.ErrNotFound を返す。
	Components []domain.ComponentName
	// Runtime は、Box の中でコンポーネントを子のプロセスとして動かす実装（componentruntime/process など）。
	// Components が空のときだけ nil にできる。
	Runtime port.ComponentRuntime
	// Tracer と Debugger は、Box の中のプロセスにアタッチする実装。nil なら、そのアタッチに domain.ErrNotReady を返す
	// （Box に権限を与えていないときなど）。
	Tracer   port.Tracer
	Debugger port.Debugger
	// Net は、Box の network namespace での接続の観測（netobserver/ebpf など）。nil なら、そのアタッチに
	// domain.ErrNotReady を返す。
	Net port.NetObserver
	// Snapshots は、Box の中のプロセスのスナップショット（0011）の設定。Dumper が nil なら、スナップショットの
	// 操作に domain.ErrNotReady を返す。
	Snapshots SnapshotConfig
	// Captures は、Box の中のプロセスのスナップショットを取る仕組み（0019 の案G）。nil なら、スナップショットの操作に domain.ErrNotReady を返す。
	Captures port.Captures
	// OnError は、呼び出し側に返さないエラーを受け取る（使われないダンプを閉じるのに失敗したとき、デバッガが命令を元に
	// 戻したあと、観測する箇所を置き直すのに失敗したときなど。ブレークポイントやデバッガを外すことには成功しているので、その操作のエラーにはしない）。
	// nil なら捨てる。
	OnError func(error)
}

// Agent は、Box の中で API を満たす。
type Agent struct {
	cfg Config

	// mu は started を守る。
	mu sync.Mutex
	// started は、エージェントが起動し、まだ止めていないプロセス。
	started map[domain.ComponentName]domain.Process
	traces  *registry[TraceID, *traceEntry]
	debugs  *registry[DebugID, debugEntry]
	nets    *registry[NetID, port.NetSession]
	// snap は、スナップショットの状態。mu とは別の鍵で守る（止めているあいだも、ほかの操作を待たせない）。
	snap *snapshots
	// caps は、スナップショットを取る仕組みのアタッチ。mu とは別の鍵で守る。
	caps *captures
	// ptrace は、デバッガの付け外しと、スナップショットを取る仕組みのアタッチを1つずつにする（どちらもプロセスに
	// ptrace を付けうるので、PausableCaptures の止める、再開するとの順番を守る）。
	ptrace sync.Mutex
}

var _ API = (*Agent)(nil)

// New は Agent を返す。
func New(cfg Config) (*Agent, error) {
	if len(cfg.Components) > 0 && cfg.Runtime == nil {
		return nil, fmt.Errorf("agent: components without a runtime: %w", domain.ErrInvalidArgument)
	}
	seen := map[domain.ComponentName]bool{}
	for _, c := range cfg.Components {
		if c == "" || seen[c] {
			return nil, fmt.Errorf("agent: component %q is empty or listed twice: %w", c, domain.ErrInvalidArgument)
		}
		seen[c] = true
	}
	cfg.Components = slices.Clone(cfg.Components)
	snap, err := newSnapshots(cfg.Snapshots, cfg.OnError)
	if err != nil {
		return nil, err
	}
	a := &Agent{
		cfg:     cfg,
		started: map[domain.ComponentName]domain.Process{},
		traces:  newRegistry[TraceID, *traceEntry]("trace"),
		debugs:  newRegistry[DebugID, debugEntry]("debug"),
		nets:    newRegistry[NetID, port.NetSession]("net"),
		snap:    snap,
		caps:    newCaptures(cfg.Captures),
	}
	snap.thawed = a.resumeCaptures
	return a, nil
}

func (a *Agent) check(name domain.ComponentName) error {
	if !slices.Contains(a.cfg.Components, name) {
		return fmt.Errorf("agent: component %q is not in this box: %w", name, domain.ErrNotFound)
	}
	return nil
}

// Build は port.BuildRunner を満たす。
func (a *Agent) Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	if err := a.check(name); err != nil {
		return err
	}
	return a.cfg.Runtime.Build(ctx, name, plan, settings)
}

// BuildInstaller は、ほかの Box がビルドしたバイナリを取り込める Config.Runtime の実装が満たす
// （componentruntime/process など）。コンポーネントの Box ではビルドせず、ビルドの Box のビルドの結果で起動する
// （docs/decisions/0006-runtime-topology.md）。ビルドの状態の正はコンポーネントの Box に置くので、ビルドの始まりと
// 失敗もここに記録する。
//
// 3つを合わせた振る舞いは port.BuildRunner.Build からビルドのコマンドの実行を除いたもの。MarkBuildRunning は
// ビルドの始まり、MarkBuildFailed は失敗（前のビルドの結果を使い続ける）、InstallBuild は成功で、binary をディレクトリに
// 複製し、次の Start と Restart はその複製と settings で起動する。ビルドの状態とプロセスの状態の変わり方は Build と同じ。
type BuildInstaller interface {
	InstallBuild(ctx context.Context, name domain.ComponentName, binary string, settings domain.Settings) error
	MarkBuildRunning(ctx context.Context, name domain.ComponentName) error
	MarkBuildFailed(ctx context.Context, name domain.ComponentName, reason string) error
}

// InstallBuild は API を満たす。Config.Runtime が BuildInstaller を満たさなければ domain.ErrNotReady を返す。
func (a *Agent) InstallBuild(ctx context.Context, name domain.ComponentName, binary string, settings domain.Settings) error {
	installer, err := a.installer(name)
	if err != nil {
		return err
	}
	return installer.InstallBuild(ctx, name, binary, settings)
}

// MarkBuildRunning は API を満たす。Config.Runtime が BuildInstaller を満たさなければ domain.ErrNotReady を返す。
func (a *Agent) MarkBuildRunning(ctx context.Context, name domain.ComponentName) error {
	installer, err := a.installer(name)
	if err != nil {
		return err
	}
	return installer.MarkBuildRunning(ctx, name)
}

// MarkBuildFailed は API を満たす。Config.Runtime が BuildInstaller を満たさなければ domain.ErrNotReady を返す。
func (a *Agent) MarkBuildFailed(ctx context.Context, name domain.ComponentName, reason string) error {
	installer, err := a.installer(name)
	if err != nil {
		return err
	}
	return installer.MarkBuildFailed(ctx, name, reason)
}

// installer は、Box に置いた name のビルドを記録する Config.Runtime を返す。
func (a *Agent) installer(name domain.ComponentName) (BuildInstaller, error) {
	if err := a.check(name); err != nil {
		return nil, err
	}
	installer, ok := a.cfg.Runtime.(BuildInstaller)
	if !ok {
		return nil, fmt.Errorf("agent: the component runtime of this box cannot record builds made in another box: %w", domain.ErrNotReady)
	}
	return installer, nil
}

// LastBuild は port.BuildRunner を満たす。
func (a *Agent) LastBuild(ctx context.Context, name domain.ComponentName) (domain.BuildStatus, error) {
	if err := a.check(name); err != nil {
		return domain.BuildStatus{}, err
	}
	return a.cfg.Runtime.LastBuild(ctx, name)
}

// Start は port.ProcessSupervisor を満たす。
func (a *Agent) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	return a.launch(ctx, name, port.ComponentRuntime.Start)
}

// StartHeld は port.ProcessSupervisor を満たす。返したプロセスには、Release の前からアタッチできる。
func (a *Agent) StartHeld(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	return a.launch(ctx, name, port.ComponentRuntime.StartHeld)
}

// Release は port.ProcessSupervisor を満たす。
func (a *Agent) Release(ctx context.Context, name domain.ComponentName) error {
	if err := a.check(name); err != nil {
		return err
	}
	return a.cfg.Runtime.Release(ctx, name)
}

// Restart は port.ProcessSupervisor を満たす。
func (a *Agent) Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	return a.launch(ctx, name, func(r port.ComponentRuntime, ctx context.Context, name domain.ComponentName) (domain.Process, error) {
		a.releaseDebuggers(ctx, name)
		return r.Restart(ctx, name)
	})
}

// releaseDebuggers は、name の起動したプロセスに付けたデバッガを外す。止める前に呼ぶ。デバッガがブレークポイントで止めたままだと、
// プロセスは SIGTERM を受け取れず、SIGKILL で終わっても、デバッガが受け取るまで残る（componentruntime/process の Stop が待ち
// 続ける）。外せなくても止めるのは続ける（外せない Delve は強制終了される）ので、エラーは Config.OnError に渡す。
func (a *Agent) releaseDebuggers(ctx context.Context, name domain.ComponentName) {
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	for _, e := range a.debugs.takeAll(func(e debugEntry) bool { return e.component == name }) {
		if err := e.detach(ctx); err != nil && a.cfg.OnError != nil {
			a.cfg.OnError(fmt.Errorf("agent: detach the debugger from %s before stopping it: %w", name, err))
		}
	}
}

// launch は、Box に置いたコンポーネント name を f（port.ComponentRuntime の Start、StartHeld、Restart のどれか）で動かし、覚える。
func (a *Agent) launch(ctx context.Context, name domain.ComponentName, f func(port.ComponentRuntime, context.Context, domain.ComponentName) (domain.Process, error)) (domain.Process, error) {
	if err := a.check(name); err != nil {
		return domain.Process{}, err
	}
	// Restart は先に止めるので、失敗しても前のプロセスは忘れる。
	a.forget(name)
	p, err := f(a.cfg.Runtime, ctx, name)
	if err != nil {
		return domain.Process{}, err
	}
	a.mu.Lock()
	a.started[name] = p
	a.mu.Unlock()
	return p, nil
}

func (a *Agent) forget(name domain.ComponentName) {
	a.mu.Lock()
	delete(a.started, name)
	a.mu.Unlock()
}

// Stop は port.ProcessSupervisor を満たす。
func (a *Agent) Stop(ctx context.Context, name domain.ComponentName) error {
	if err := a.check(name); err != nil {
		return err
	}
	a.forget(name)
	a.releaseDebuggers(ctx, name)
	return a.cfg.Runtime.Stop(ctx, name)
}

// State は port.ProcessSupervisor を満たす。
func (a *Agent) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	if err := a.check(name); err != nil {
		return "", err
	}
	return a.cfg.Runtime.State(ctx, name)
}

// States は port.ProcessSupervisor を満たす。Box に置いたコンポーネントの変化だけを流す。
func (a *Agent) States(ctx context.Context) (<-chan domain.StateChange, error) {
	if len(a.cfg.Components) == 0 {
		out := make(chan domain.StateChange)
		go func() {
			<-ctx.Done()
			close(out)
		}()
		return out, nil
	}
	in, err := a.cfg.Runtime.States(ctx)
	if err != nil {
		return nil, err
	}
	out := make(chan domain.StateChange)
	go func() {
		defer close(out)
		for c := range in {
			if !slices.Contains(a.cfg.Components, c.Component) {
				continue
			}
			select {
			case out <- c:
			case <-ctx.Done():
				// in は ctx が終わると閉じるので、読み切ってから閉じる。
				for range in {
				}
				return
			}
		}
	}()
	return out, nil
}

// Running は port.ProcessSupervisor を満たす。started は、自分で終わったプロセスも attachable が忘れるまで残すので、使わない。
func (a *Agent) Running(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	if err := a.check(name); err != nil {
		return domain.Process{}, err
	}
	return a.cfg.Runtime.Running(ctx, name)
}

// LoadedSettings は port.ProcessSupervisor を満たす。
func (a *Agent) LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error) {
	if err := a.check(name); err != nil {
		return domain.Settings{}, err
	}
	return a.cfg.Runtime.LoadedSettings(ctx, name)
}

// Logs は port.LogSource を満たす。
func (a *Agent) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	if err := a.check(name); err != nil {
		return nil, err
	}
	return a.cfg.Runtime.Logs(ctx, name, kind)
}

// ResetData は port.DataResetter を満たす。
func (a *Agent) ResetData(ctx context.Context, name domain.ComponentName) error {
	if err := a.check(name); err != nil {
		return err
	}
	return a.cfg.Runtime.ResetData(ctx, name)
}

// SetArgChanges は port.LaunchArgs を満たす。
func (a *Agent) SetArgChanges(ctx context.Context, name domain.ComponentName, changes domain.ArgChanges) error {
	if err := a.check(name); err != nil {
		return err
	}
	return a.cfg.Runtime.SetArgChanges(ctx, name, changes)
}

// RecordDataWriter は port.DataVersions を満たす。
func (a *Agent) RecordDataWriter(ctx context.Context, name domain.ComponentName, w domain.DataWriter) error {
	if err := a.check(name); err != nil {
		return err
	}
	return a.cfg.Runtime.RecordDataWriter(ctx, name, w)
}

// DataHistory は port.DataVersions を満たす。
func (a *Agent) DataHistory(ctx context.Context, name domain.ComponentName) (domain.DataHistory, error) {
	if err := a.check(name); err != nil {
		return domain.DataHistory{}, err
	}
	return a.cfg.Runtime.DataHistory(ctx, name)
}

// attachable は、アタッチしてよいプロセスを、エージェントが起動したときの値で返す。呼び出し側が渡した BinaryPath は使わない。
// アタッチの相手（eBPF の uprobe を張るファイル、Delve に渡すファイル）を、通信の向こうから指せないようにするため。
// コンポーネントのプロセスがなければ（自分で終わった、止めた）、何度聞かれても domain.ErrProcessExited で断る。状態が動いているもので
// なければ、起動したプロセスを忘れる。終わったプロセスの PID が別のプロセスに使い回されたとき、そのプロセスにアタッチしないため。
func (a *Agent) attachable(ctx context.Context, p domain.Process) (domain.Process, error) {
	if err := a.check(p.Component); err != nil {
		return domain.Process{}, err
	}
	started, ok := a.startedProcess(p)
	state, err := a.cfg.Runtime.State(ctx, p.Component)
	if err != nil {
		return domain.Process{}, err
	}
	if !ok {
		if hasNoProcess(state) {
			return domain.Process{}, exitedError(p, state)
		}
		return domain.Process{}, fmt.Errorf("agent: process %d of %s was not started by this agent: %w", p.PID, p.Component, domain.ErrNotFound)
	}
	if state != domain.StateRunning && state != domain.StateInitializing {
		a.mu.Lock()
		if cur, ok := a.started[p.Component]; ok && cur.PID == started.PID {
			delete(a.started, p.Component)
		}
		a.mu.Unlock()
		if hasNoProcess(state) {
			return domain.Process{}, exitedError(p, state)
		}
		return domain.Process{}, fmt.Errorf("agent: process %d of %s is %s: %w", p.PID, p.Component, state, domain.ErrNotFound)
	}
	// 状態を見ているあいだに起動し直していたら、新しいプロセスは呼び出し側の指したものではない。
	if _, ok := a.startedProcess(p); !ok {
		return domain.Process{}, fmt.Errorf("agent: process %d of %s was restarted: %w", p.PID, p.Component, domain.ErrNotFound)
	}
	return started, nil
}

// hasNoProcess は、状態 state のコンポーネントに、動いているプロセスがないかを返す。止まっている、自分で終わったか起動に失敗した、
// 止まったままビルドしている、のどれか。純粋な関数。
func hasNoProcess(state domain.ComponentState) bool {
	switch state {
	case domain.StateStopped, domain.StateFailed, domain.StateBuilding:
		return true
	}
	return false
}

func exitedError(p domain.Process, state domain.ComponentState) error {
	return fmt.Errorf("agent: process %d of %s (the component is %s): %w", p.PID, p.Component, state, domain.ErrProcessExited)
}

func (a *Agent) startedProcess(p domain.Process) (domain.Process, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	started, ok := a.started[p.Component]
	if !ok || started.PID != p.PID {
		return domain.Process{}, false
	}
	return started, true
}

// AttachTrace は API を満たす。
func (a *Agent) AttachTrace(ctx context.Context, p domain.Process) (TraceID, error) {
	if a.cfg.Tracer == nil {
		return "", fmt.Errorf("agent: no tracer in this box: %w", domain.ErrNotReady)
	}
	p, err := a.attachable(ctx, p)
	if err != nil {
		return "", err
	}
	s, err := a.cfg.Tracer.Attach(ctx, p)
	if err != nil {
		return "", err
	}
	return keep(ctx, a.traces.add(&traceEntry{session: s, pid: p.PID}), a.DetachTrace)
}

// SetProbes は API を満たす。置いた観測する箇所は、デバッガが命令を元に戻したあとに置き直すために覚えておく
// （reprobe）。
func (a *Agent) SetProbes(ctx context.Context, id TraceID, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	e, err := a.traces.get(id)
	if err != nil {
		return nil, err
	}
	return e.setProbes(ctx, probes)
}

// TraceEvents は API を満たす。
func (a *Agent) TraceEvents(_ context.Context, id TraceID) (Feed[domain.TracerEvent], error) {
	e, err := a.traces.get(id)
	if err != nil {
		return Feed[domain.TracerEvent]{}, err
	}
	return Feed[domain.TracerEvent]{C: e.session.Events()}, nil
}

// DetachTrace は API を満たす。
func (a *Agent) DetachTrace(ctx context.Context, id TraceID) error {
	e, err := a.traces.take(id)
	if err != nil {
		return err
	}
	return e.session.Detach(ctx)
}

// AttachDebug は API を満たす。
func (a *Agent) AttachDebug(ctx context.Context, p domain.Process) (DebugID, error) {
	if a.cfg.Debugger == nil {
		return "", fmt.Errorf("agent: no debugger in this box: %w", domain.ErrNotReady)
	}
	p, err := a.attachable(ctx, p)
	if err != nil {
		return "", err
	}
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	// 順番を待つあいだに止める操作（releaseDebuggers）が済んでいたら、終わるプロセスに付けない。
	if _, ok := a.startedProcess(p); !ok {
		return "", fmt.Errorf("agent: process %d of %s was stopped: %w", p.PID, p.Component, domain.ErrNotFound)
	}
	// ptrace は1つのプロセスに1つなので、同じプロセスのスナップショットを取る仕組みを止めてから付ける（PausableCaptures）。
	if err := a.caps.pause(ctx, p.PID); err != nil {
		return "", err
	}
	s, err := a.cfg.Debugger.Attach(ctx, p)
	if err != nil {
		return "", errors.Join(err, a.resumeCapturesLocked(ctx, p.PID))
	}
	return keep(ctx, a.debugs.add(debugEntry{session: s, component: p.Component, pid: p.PID}), a.detachDebugLocked)
}

// abandonTimeout は、呼び出し側がいなくなったデタッチの完了を待つ上限。
const abandonTimeout = 15 * time.Second

// keep は、アタッチしたものの ID を返す。アタッチしているあいだに呼び出し側がいなくなっていたら（ctx が終わっていたら）、detach で
// 外して ctx のエラーを返す。ID を受け取る相手がいないと、だれも外せないため。
func keep[ID ~string](ctx context.Context, id ID, detach func(context.Context, ID) error) (ID, error) {
	err := ctx.Err()
	if err == nil {
		return id, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abandonTimeout)
	defer cancel()
	return "", errors.Join(fmt.Errorf("agent: the caller left while attaching: %w", err), detach(ctx, id))
}

func (a *Agent) debug(id DebugID) (port.DebugSession, error) {
	e, err := a.debugs.get(id)
	return e.session, err
}

// SetBreakpoint は API を満たす。
func (a *Agent) SetBreakpoint(ctx context.Context, id DebugID, loc domain.Location) (domain.Breakpoint, error) {
	s, err := a.debug(id)
	if err != nil {
		return domain.Breakpoint{}, err
	}
	return s.SetBreakpoint(ctx, loc)
}

// ClearBreakpoint は API を満たす。外したあと、同じプロセスの観測する箇所を置き直す（reprobe）。
func (a *Agent) ClearBreakpoint(ctx context.Context, id DebugID, bp domain.BreakpointID) error {
	e, err := a.debugs.get(id)
	if err != nil {
		return err
	}
	if err := e.session.ClearBreakpoint(ctx, bp); err != nil {
		return err
	}
	a.reprobe(ctx, e.pid)
	return nil
}

// Stack は API を満たす。
func (a *Agent) Stack(ctx context.Context, id DebugID, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error) {
	s, err := a.debug(id)
	if err != nil {
		return nil, nil, err
	}
	return s.Stack(ctx, g, depth)
}

// LoadValue は API を満たす。
func (a *Agent) LoadValue(ctx context.Context, id DebugID, ref domain.ValueRef) (domain.Value, error) {
	s, err := a.debug(id)
	if err != nil {
		return domain.Value{}, err
	}
	return s.LoadValue(ctx, ref)
}

// Continue は API を満たす。
func (a *Agent) Continue(ctx context.Context, id DebugID) error {
	s, err := a.debug(id)
	if err != nil {
		return err
	}
	return s.Continue(ctx)
}

// Stopped は API を満たす。
func (a *Agent) Stopped(_ context.Context, id DebugID) (Feed[domain.StopEvent], error) {
	s, err := a.debug(id)
	if err != nil {
		return Feed[domain.StopEvent]{}, err
	}
	return Feed[domain.StopEvent]{C: s.Stopped()}, nil
}

// DetachDebug は API を満たす。同じプロセスにほかのデバッガがなく、スナップショットのために止めてもいなければ、
// 止めていたスナップショットを取る仕組みを再開する。
func (a *Agent) DetachDebug(ctx context.Context, id DebugID) error {
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	return a.detachDebugLocked(ctx, id)
}

// detachDebugLocked は DetachDebug の中身。a.ptrace を持って呼ぶ。
func (a *Agent) detachDebugLocked(ctx context.Context, id DebugID) error {
	e, err := a.debugs.take(id)
	if err != nil {
		return err
	}
	err = e.detach(ctx)
	// 外すのに失敗しても、命令の一部はもう元に戻っているかもしれないので置き直す。
	a.reprobe(ctx, e.pid)
	return errors.Join(err, a.resumeCapturesLocked(context.WithoutCancel(ctx), e.pid))
}

// debugging は、プロセス pid にデバッガを付けているかを返す。
func (a *Agent) debugging(pid int) bool {
	return len(a.debugs.filter(func(e debugEntry) bool { return e.pid == pid })) > 0
}

// reprobe は、プロセス pid の追跡の観測する箇所を、いったん外して置き直す。
//
// デバッガ（Delve）のブレークポイントと eBPF の uprobe を同じアドレスに置くと、ブレークポイントを外すときにデバッガが
// 元の命令を書き戻し、そのアドレスの uprobe の割り込みの命令も消える（docs/experiments/0017-ebpf-delve-coexist.md、
// 「Delve が先」の場合）。デバッガはエラーを返さず、記録が黙って欠けるので、デバッガが命令を元に戻す操作（ブレークポイントを
// 外す、デバッガを外す）のたびに置き直す（0017 の案A）。外して置き直すあいだの、ごく短いあいだの記録は欠けうる。
// 置き直しのエラーは Config.OnError に渡す。
//
// 呼び出し側が待つのをやめても（ctx が終わっても）、置き直すところまで行う。外したところで止めると、記録が黙って止まる。
func (a *Agent) reprobe(ctx context.Context, pid int) {
	ctx = context.WithoutCancel(ctx)
	for _, e := range a.traces.filter(func(e *traceEntry) bool { return e.pid == pid }) {
		if err := e.reprobe(ctx); err != nil && a.cfg.OnError != nil {
			a.cfg.OnError(fmt.Errorf("agent: set probes again in process %d after the debugger restored instructions: %w", pid, err))
		}
	}
}

// Close は、アタッチをすべて外す（ReleaseAttachments）。エージェントを終えるときに呼ぶ。プロセスは終わらせない（終わらせるのは
// Runtime の役目）。
func (a *Agent) Close(ctx context.Context) error { return a.ReleaseAttachments(ctx) }

// ReleaseAttachments は API を満たす。スナップショットのために止めているプロセスも動かす。鍵を待つあいだに ctx が終わったら、呼び出し側は
// 待つのをやめて新しく付け始めているかもしれないので、呼ばれたときにあったものだけを外す。
func (a *Agent) ReleaseAttachments(ctx context.Context) error {
	traces, debugs, nets, sessions := a.traces.leftovers(), a.debugs.leftovers(), a.nets.leftovers(), a.caps.sessions.leftovers()
	// 止めていたプロセスを動かすと、スナップショットを取る仕組みを再開する（resumeCaptures が ptrace の鍵を取る）ので、鍵を取る前に行う。
	snapErr := a.snap.close(ctx)
	// アタッチの途中のデバッガが終わるのを待ってから外す。
	a.ptrace.Lock()
	defer a.ptrace.Unlock()
	// 外すのには時間がかかるので、先にすべて表から外す。外しているあいだに付けられたものを巻き込まないため。
	left := struct {
		traces   []*traceEntry
		debugs   []debugEntry
		nets     []port.NetSession
		captures []captureEntry
	}{traces(ctx), debugs(ctx), nets(ctx), sessions(ctx)}
	var errs []error
	for _, e := range left.captures {
		discardEvents(e.session)
		errs = append(errs, e.session.Close(ctx))
	}
	for _, e := range left.traces {
		errs = append(errs, e.session.Detach(ctx))
	}
	for _, e := range left.debugs {
		errs = append(errs, e.detach(ctx))
	}
	for _, s := range left.nets {
		errs = append(errs, s.Detach(ctx))
	}
	return errors.Join(append(errs, snapErr)...)
}

// traceEntry は、アタッチした追跡と、置いた観測する箇所。
type traceEntry struct {
	session port.TraceSession
	pid     int
	// mu は、置く操作（setProbes と reprobe）を1つずつにし、probes を守る。
	mu     sync.Mutex
	probes []domain.Probe
}

// setProbes は観測する箇所を置く。追跡の方式が断った定義は、置き直しても断られるので覚えない。
func (e *traceEntry) setProbes(ctx context.Context, probes []domain.Probe) ([]domain.RejectedProbe, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rejected, err := e.session.SetProbes(ctx, probes)
	if err != nil {
		return nil, err
	}
	e.probes, _ = domain.SplitRejected(probes, rejected)
	return rejected, nil
}

// reprobe は、置いた観測する箇所をいったん外して置き直す。同じ箇所を置き直しても書き込み直さない実装があるので、
// 先に外す（0017 の実験で、外して置き直すと戻ることを確かめた）。
func (e *traceEntry) reprobe(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.probes) == 0 {
		return nil
	}
	if _, err := e.session.SetProbes(ctx, nil); err != nil {
		return err
	}
	rejected, err := e.session.SetProbes(ctx, e.probes)
	if err != nil {
		return err
	}
	// 前は置けた定義なので、断られたら黙って欠けさせずに知らせる。
	var errs []error
	for _, r := range rejected {
		errs = append(errs, fmt.Errorf("probe %q: %s", r.ID, r.Reason))
	}
	return errors.Join(errs...)
}

// debugEntry は、アタッチしたデバッガ。
type debugEntry struct {
	session   port.DebugSession
	component domain.ComponentName
	pid       int
}

// debugDetachTimeout は、デバッガを外すのを待つ上限。ふつうは1秒もかからない。
const debugDetachTimeout = 10 * time.Second

// detach はデバッガを外す。答えないデバッガを待ち続けると、ptrace の鍵を放さず、コンポーネントの停止も終わらないので、上限で打ち切る
// （Delve は、ctx が終わると強制終了される）。
func (e debugEntry) detach(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, debugDetachTimeout)
	defer cancel()
	return e.session.Detach(ctx)
}

// newID は推測できない ID を返す。
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read はエラーを返さない（Go 1.24 以降）。
	return hex.EncodeToString(b[:])
}
