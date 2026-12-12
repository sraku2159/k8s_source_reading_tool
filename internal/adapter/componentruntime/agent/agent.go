// Package agent は、各箱のエージェントの API を呼んで port.ComponentRuntime を満たす実装（バックエンドの側）。
// コンポーネントの名前で、それを置いた箱のエージェントに振り分ける（docs/decisions/0006-runtime-topology.md の
// 「決めたこと」の3と6）。
package agent

import (
	"context"
	"fmt"
	"sync"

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
	return a.Build(ctx, name, plan, settings)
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
	for _, in := range ins {
		wg.Go(func() {
			for c := range in {
				select {
				case out <- c:
				case <-ctx.Done():
				}
			}
		})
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

// Logs は port.LogSource を満たす。
func (r *Runtime) Logs(ctx context.Context, name domain.ComponentName, kind domain.LogKind) (<-chan domain.LogLine, error) {
	a, err := r.agent(name)
	if err != nil {
		return nil, err
	}
	return a.Logs(ctx, name, kind)
}

// ResetData は port.DataResetter を満たす。
func (r *Runtime) ResetData(ctx context.Context, name domain.ComponentName) error {
	a, err := r.agent(name)
	if err != nil {
		return err
	}
	return a.ResetData(ctx, name)
}
