// Package agent は、各コンテナのエージェントの API を呼んで port.ComponentRuntime を満たす実装（バックエンドの側）。
// コンポーネントの名前で、それを置いたコンテナのエージェントに振り分ける（docs/decisions/0006-runtime-topology.md の
// 「決めたこと」の3と6）。
package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Box は、1つのコンテナのエージェントと、そのコンテナに置いたコンポーネント。
type Box struct {
	Agent      boxagent.API
	Components []domain.ComponentName
}

// Runtime は port.ComponentRuntime を満たす。
type Runtime struct {
	boxes  []Box
	byName map[domain.ComponentName]boxagent.API
	// build は、ビルドのコンテナのエージェント。nil なら、各コンポーネントはそれを置いたコンテナでビルドする。
	build boxagent.API
}

var _ port.ComponentRuntime = (*Runtime)(nil)

// New は、boxes のエージェントに振り分ける Runtime を返す。1つのコンポーネントを2つのコンテナに置いたときは
// domain.ErrInvalidArgument を返す。
func New(boxes ...Box) (*Runtime, error) {
	r := &Runtime{byName: map[domain.ComponentName]boxagent.API{}}
	for _, b := range boxes {
		if b.Agent == nil || len(b.Components) == 0 {
			return nil, fmt.Errorf("agent runtime: a box without an agent or components: %w", domain.ErrInvalidArgument)
		}
		for _, c := range b.Components {
			if _, dup := r.byName[c]; dup {
				return nil, fmt.Errorf("agent runtime: component %q is in two boxes: %w", c, domain.ErrInvalidArgument)
			}
			r.byName[c] = b.Agent
		}
		r.boxes = append(r.boxes, b)
	}
	return r, nil
}

// NewWithBuildBox は、ビルドをビルドのコンテナのエージェント build で行い、起動などを boxes のエージェントに振り分ける
// Runtime を返す（docs/decisions/0006-runtime-topology.md）。build のコンテナは、boxes のすべてのコンポーネントを
// ビルドできるようにしておき、ビルドの出力（計画の Binary）は、各コンテナから同じパスで読める共有ボリュームに置く。
//
// Build は、コンポーネントのコンテナにビルドの始まりを記録し（MarkBuildRunning）、ビルドのコンテナでビルドして、成功したら
// コンポーネントのコンテナに計画の Binary を取り込ませ（InstallBuild）、失敗したら失敗を記録する（MarkBuildFailed）。
// ビルドの状態の正はコンポーネントのコンテナに置くので、State、States、LastBuild はコンポーネントのコンテナから読む。
// ビルドのログ（domain.LogBuild）は、コマンドの出力を持つビルドのコンテナから読む。
func NewWithBuildBox(build boxagent.API, boxes ...Box) (*Runtime, error) {
	if build == nil {
		return nil, fmt.Errorf("agent runtime: no agent for the build box: %w", domain.ErrInvalidArgument)
	}
	r, err := New(boxes...)
	if err != nil {
		return nil, err
	}
	r.build = build
	return r, nil
}

func (r *Runtime) agent(name domain.ComponentName) (boxagent.API, error) {
	a, ok := r.byName[name]
	if !ok {
		return nil, fmt.Errorf("agent runtime: no box has component %q: %w", name, domain.ErrNotFound)
	}
	return a, nil
}

// ReleaseAttachments は、すべての Box のエージェントに、付けたまま残っているもの（ブレークポイントの Delve、記録の観測など）を外させる
// （boxagent.API.ReleaseAttachments）。前のバックエンドが強制終了していると残っているので、バックエンドが始まったとき、アタッチする
// 前に1回呼ぶ。外せない Box があっても、ほかの Box では外し、エラーをまとめて返す。
func (r *Runtime) ReleaseAttachments(ctx context.Context) error {
	return r.eachBox(func(b Box) error {
		if err := b.Agent.ReleaseAttachments(ctx); err != nil {
			return fmt.Errorf("release the attachments in the box of %v: %w", b.Components, err)
		}
		return nil
	})
}

// eachBox は、すべての Box に同時に fn を行い、エラーをまとめて返す。応えないエージェントが1つあっても、ほかの Box を待たせない。
func (r *Runtime) eachBox(fn func(Box) error) error {
	errs := make([]error, len(r.boxes))
	var wg sync.WaitGroup
	for i, b := range r.boxes {
		wg.Go(func() { errs[i] = fn(b) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// errAbandonedBuild は、前のバックエンドが、ビルドの終わりを記録する前にいなくなったこと。画面は、この文で見分けて、書き換えの誤りとは
// 別の説明を出す（ui/src/pages/overview/BuildFailureAlert.tsx の isAbandonedBuild）。
var errAbandonedBuild = errors.New("the backend restarted before this build finished; build the component again")

// FailAbandonedBuilds は、前のバックエンドがビルドの途中（MarkBuildRunning と、InstallBuild か MarkBuildFailed のあいだ）で強制終了して、
// ビルド中のまま残ったコンポーネントを、ビルドの失敗にする。ビルドのコンテナのビルドは、頼んだバックエンドとの接続が切れると止まるので、
// 終わりを記録するものがもういない。残すと、止まっているコンポーネントが動いている側に数えられ、データの初期化などが断られ続ける。
// バックエンドは1つだけなので、始まったとき、自分のビルドを始める前に1回呼ぶ。聞けないコンポーネントがあっても、ほかは直し、エラーを
// まとめて返す。
func (r *Runtime) FailAbandonedBuilds(ctx context.Context) error {
	if r.build == nil {
		return nil // コンポーネントのコンテナがビルドし、終わりも自分で記録する。
	}
	return r.eachBox(func(b Box) error {
		var errs []error
		for _, name := range b.Components {
			last, err := b.Agent.LastBuild(ctx, name)
			if err == nil && last.Phase == domain.BuildRunning {
				err = b.Agent.MarkBuildFailed(ctx, name, errAbandonedBuild.Error())
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("finish the abandoned build of %s: %w", name, err))
			}
		}
		return errors.Join(errs...)
	})
}

// Build は port.BuildRunner を満たす。
func (r *Runtime) Build(ctx context.Context, name domain.ComponentName, plan domain.BuildPlan, settings domain.Settings) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	if r.build == nil {
		return a.Build(ctx, name, plan, settings)
	}
	if err := a.MarkBuildRunning(ctx, name); err != nil {
		return err
	}
	if err := r.build.Build(ctx, name, plan, settings); err != nil {
		// ctx が終わっても、コンポーネントのコンテナがビルドの途中のまま残らないように記録する。
		if markErr := a.MarkBuildFailed(context.WithoutCancel(ctx), name, err.Error()); markErr != nil {
			return errors.Join(err, markErr)
		}
		return err
	}
	return a.InstallBuild(ctx, name, plan.Binary, settings)
}

// LastBuild は port.BuildRunner を満たす。
func (r *Runtime) LastBuild(ctx context.Context, name domain.ComponentName) (domain.BuildStatus, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.BuildStatus{}, err
	}
	return a.LastBuild(ctx, name)
}

// Start は port.ProcessSupervisor を満たす。返す domain.Process の PID はコンテナの中の PID。
func (r *Runtime) Start(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.Process{}, err
	}
	return a.Start(ctx, name)
}

// StartHeld は port.ProcessSupervisor を満たす。返す domain.Process の PID はコンテナの中の PID。
func (r *Runtime) StartHeld(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.Process{}, err
	}
	return a.StartHeld(ctx, name)
}

// Release は port.ProcessSupervisor を満たす。
func (r *Runtime) Release(ctx context.Context, name domain.ComponentName) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	return a.Release(ctx, name)
}

// Stop は port.ProcessSupervisor を満たす。
func (r *Runtime) Stop(ctx context.Context, name domain.ComponentName) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	return a.Stop(ctx, name)
}

// Restart は port.ProcessSupervisor を満たす。
func (r *Runtime) Restart(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.Process{}, err
	}
	return a.Restart(ctx, name)
}

// State は port.ProcessSupervisor を満たす。
func (r *Runtime) State(ctx context.Context, name domain.ComponentName) (domain.ComponentState, error) {
	a, err := r.agent(name)
	if err != nil {
		return "", err
	}
	return a.State(ctx, name)
}

// States は port.ProcessSupervisor を満たす。すべてのコンテナの変化を1つのチャネルにまとめる。同じコンテナの変化は
// 起きた順に流し、コンテナをまたいだ順は届いた順にする。どれかのコンテナで始められなければ、始めた分を止めてエラーを返す。
// コンテナのエージェントとのストリームが切れたら（boxagent.API は接続が切れると閉じてよい）、求め直して続ける。返すチャネルは
// port の決まりどおり ctx が終わるまで閉じない。切れていたあいだの変化は流れない。
func (r *Runtime) States(ctx context.Context) (<-chan domain.StateChange, error) {
	ctx, cancel := context.WithCancel(ctx)
	var ins []<-chan domain.StateChange
	for _, b := range r.boxes {
		in, err := b.Agent.States(ctx)
		if err != nil {
			cancel()
			for _, started := range ins {
				for range started {
				}
			}
			return nil, err
		}
		ins = append(ins, in)
	}
	out := make(chan domain.StateChange)
	var wg sync.WaitGroup
	for i, in := range ins {
		a := r.boxes[i].Agent
		wg.Go(func() { resubscribe(ctx, in, out, a.States, nil) })
	}
	go func() {
		wg.Wait()
		cancel()
		close(out)
	}()
	return out, nil
}

// Running は port.ProcessSupervisor を満たす。返す domain.Process の PID はコンテナの中の PID。
func (r *Runtime) Running(ctx context.Context, name domain.ComponentName) (domain.Process, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.Process{}, err
	}
	return a.Running(ctx, name)
}

// LoadedSettings は port.ProcessSupervisor を満たす。
func (r *Runtime) LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.Settings{}, err
	}
	return a.LoadedSettings(ctx, name)
}

// Logs は port.LogSource を満たす。ビルドのコンテナを使うときは、ビルドのログをビルドのコンテナから読む。
// エージェントとのストリームが切れたら、求め直して続ける。求め直すとエージェントはそれまでのログをもう一度流すので、
// 流し済みの行を捨てて続きだけを流す（logHistory）。返すチャネルは port の決まりどおり ctx が終わるまで閉じない。
func (r *Runtime) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	a, err := r.agent(name)
	if err != nil {
		return nil, err
	}
	if kind == domain.LogBuild && r.build != nil {
		a = r.build
	}
	in, err := a.Logs(ctx, name, kind)
	if err != nil {
		return nil, err
	}
	out := make(chan domain.LogLine)
	again := func(ctx context.Context) (<-chan domain.LogLine, error) { return a.Logs(ctx, name, kind) }
	go func() {
		defer close(out)
		resubscribe(ctx, in, out, again, &logHistory{})
	}()
	return out, nil
}

// ResetData は port.DataResetter を満たす。
func (r *Runtime) ResetData(ctx context.Context, name domain.ComponentName) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	return a.ResetData(ctx, name)
}

// SetArgChanges は port.LaunchArgs を満たす。
func (r *Runtime) SetArgChanges(ctx context.Context, name domain.ComponentName, changes domain.ArgChanges) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	return a.SetArgChanges(ctx, name, changes)
}

// RecordDataWriter は port.DataVersions を満たす。
func (r *Runtime) RecordDataWriter(ctx context.Context, name domain.ComponentName, w domain.DataWriter) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	return a.RecordDataWriter(ctx, name, w)
}

// DataHistory は port.DataVersions を満たす。
func (r *Runtime) DataHistory(ctx context.Context, name domain.ComponentName) (domain.DataHistory, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.DataHistory{}, err
	}
	return a.DataHistory(ctx, name)
}
