// Package agent は、各箱のエージェントの API を呼んで port.ComponentRuntime を満たす実装（バックエンドの側）。
// コンポーネントの名前で、それを置いた箱のエージェントに振り分ける（docs/decisions/0006-runtime-topology.md の
// 「決めたこと」の3と6）。
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	boxagent "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/agent"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
)

// Box は、1つの箱のエージェントと、その箱に置いたコンポーネント。
type Box struct {
	Agent      boxagent.API
	Components []domain.ComponentName
}

// Runtime は port.ComponentRuntime を満たす。
type Runtime struct {
	boxes  []Box
	byName map[domain.ComponentName]boxagent.API
	// build は、ビルドの箱のエージェント。nil なら、各コンポーネントはそれを置いた箱でビルドする。
	build boxagent.API
}

var _ port.ComponentRuntime = (*Runtime)(nil)

// New は、boxes のエージェントに振り分ける Runtime を返す。1つのコンポーネントを2つの箱に置いたときは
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

// NewWithBuildBox は、ビルドをビルドの箱のエージェント build で行い、起動などを boxes のエージェントに振り分ける
// Runtime を返す（docs/decisions/0006-runtime-topology.md）。build の箱は、boxes のすべてのコンポーネントを
// ビルドできるようにしておき、ビルドの出力（計画の Binary）は、各箱から同じパスで読める共有の置き場に置く。
//
// Build は、コンポーネントの箱にビルドの始まりを記録し（MarkBuildRunning）、ビルドの箱でビルドして、成功したら
// コンポーネントの箱に計画の Binary を取り込ませ（InstallBuild）、失敗したら失敗を記録する（MarkBuildFailed）。
// ビルドの状態の正はコンポーネントの箱に置くので、State、States、LastBuild はコンポーネントの箱から読む。
// ビルドのログ（domain.LogBuild）は、コマンドの出力を持つビルドの箱から読む。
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
		// ctx が終わっても、コンポーネントの箱がビルドの途中のまま残らないように記録する。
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

// Start は port.ProcessSupervisor を満たす。返す domain.Process の PID は箱の中の PID。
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

// States は port.ProcessSupervisor を満たす。すべての箱の変化を1つのチャネルにまとめる。同じ箱の変化は
// 起きた順に流し、箱をまたいだ順は届いた順にする。どれかの箱で始められなければ、始めた分を止めて誤りを返す。
// 箱のエージェントとの流れが切れたら（boxagent.API は接続が切れると閉じてよい）、求め直して続ける。返すチャネルは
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

// LoadedSettings は port.ProcessSupervisor を満たす。
func (r *Runtime) LoadedSettings(ctx context.Context, name domain.ComponentName) (domain.Settings, error) {
	a, err := r.agent(name)
	if err != nil {
		return domain.Settings{}, err
	}
	return a.LoadedSettings(ctx, name)
}

// Logs は port.LogSource を満たす。ビルドの箱を使うときは、ビルドのログをビルドの箱から読む。
// エージェントとの流れが切れたら、求め直して続ける。求め直すとエージェントはそれまでのログをもう一度流すので、
// 最後に流した行まで（その時刻より前の行と、同じ時刻で同じ文の行）を捨ててから続きを流す。返すチャネルは
// port の決まりどおり ctx が終わるまで閉じない。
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
		resubscribe(ctx, in, out, again, newLogReplay)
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

// 流れを求め直す間隔。求め直しに失敗するたびに2倍にし、resubscribeMaxWait で止める。テストが短くする。
var (
	resubscribeWait    = time.Second
	resubscribeMaxWait = 10 * time.Second
)

// resubscribe は、in を out に読み手の速さで流し、in が閉じたら again で求め直して続ける。ctx が終わるまで戻らない
// （out は閉じない）。求め直しに失敗したら、間隔を空けて試し続ける（箱のエージェントが起動し直している途中など）。
//
// replay は、求め直した流れの頭で、すでに流したものを捨てるかを決める関数を作る。nil なら何も捨てない。replay には
// それまでに流したものを順に渡し、作った関数は、求め直した流れの頭から、false を返すまで呼ぶ。
func resubscribe[T any](ctx context.Context, in <-chan T, out chan<- T, again func(context.Context) (<-chan T, error), replay func([]T) func(T) bool) {
	var sent []T
	var skip func(T) bool
	for {
		for open := true; open; {
			var v T
			select {
			case v, open = <-in:
			case <-ctx.Done():
				return
			}
			if !open {
				break
			}
			if skip != nil {
				if skip(v) {
					continue
				}
				skip = nil
			}
			select {
			case out <- v:
			case <-ctx.Done():
				return
			}
			if replay != nil {
				sent = keepTail(append(sent, v))
			}
		}
		next, ok := subscribeAgain(ctx, again)
		if !ok {
			return
		}
		in = next
		if replay != nil {
			skip = replay(sent)
		}
	}
}

// keepTail は、捨てる行を決めるのに要る分（最後の時刻の行）だけを残す。
func keepTail[T any](sent []T) []T {
	const keep = 64
	if len(sent) > 2*keep {
		return slices.Clone(sent[len(sent)-keep:])
	}
	return sent
}

// subscribeAgain は、again が成功するまで間隔を空けて呼ぶ。ctx が終わったら false を返す。
func subscribeAgain[T any](ctx context.Context, again func(context.Context) (<-chan T, error)) (<-chan T, bool) {
	wait := resubscribeWait
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		if next, err := again(ctx); err == nil {
			return next, true
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, false
		case <-t.C:
		}
		wait = min(2*wait, resubscribeMaxWait)
	}
}

// newLogReplay は、それまでに流したログの行 sent から、求め直した流れの頭で捨てる行を決める関数を返す。
// 最後に流した行の時刻より前の行と、その時刻と同じで、その時刻に流した行と同じ文の行を捨てる（同じ時刻に同じ文が
// 何度も出たときは、流した回数まで捨てる）。
func newLogReplay(sent []domain.LogLine) func(domain.LogLine) bool {
	if len(sent) == 0 {
		return func(domain.LogLine) bool { return false }
	}
	last := sent[len(sent)-1].Time
	seen := map[string]int{}
	for _, l := range sent {
		if l.Time.Equal(last) {
			seen[l.Text]++
		}
	}
	return func(l domain.LogLine) bool {
		if l.Time.Before(last) {
			return true
		}
		if l.Time.Equal(last) && seen[l.Text] > 0 {
			seen[l.Text]--
			return true
		}
		return false
	}
}
