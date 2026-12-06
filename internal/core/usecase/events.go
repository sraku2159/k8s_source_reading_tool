package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Step は、クラスタの用意と起動の手順の1つ。
type Step string

const (
	StepCreateMachine Step = "create-machine"
	StepInstallTool   Step = "install-tool"
	StepResolveSource Step = "resolve-source"
	StepFetchSource   Step = "fetch-source"
	StepBuild         Step = "build"
	StepStop          Step = "stop"
	StepResetData     Step = "reset-data"
	StepStart         Step = "start"
)

// Status は手順の進み具合。
type Status string

const (
	StatusStarted   Status = "started"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
)

// ProgressEvent は、domain.UIEventClusterProgress のイベントの Data。手順を始めたとき、終わったときに1つずつ配信する。
type ProgressEvent struct {
	Step Step `json:"step"`
	// Target は手順の対象（マシンの名前、ツールと版、参照先、コミット、コンポーネントの名前）。
	Target string `json:"target,omitempty"`
	Status Status `json:"status"`
	// Error は失敗したときの理由。
	Error string `json:"error,omitempty"`
}

// ComponentStateEvent は、domain.UIEventComponentState のイベントの Data。全体図の状態の表示に使う。
type ComponentStateEvent struct {
	Component string    `json:"component"`
	State     string    `json:"state"`
	Time      time.Time `json:"time"`
	Reason    string    `json:"reason,omitempty"`
}

func (c *Cluster) publish(ctx context.Context, kind domain.UIEventKind, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s event: %w", kind, err)
	}
	if _, err := c.events.Publish(ctx, kind, data); err != nil {
		return fmt.Errorf("publish %s event: %w", kind, err)
	}
	return nil
}

// step は、手順の始まりと終わりを UI に配信しながら fn を実行する。fn の失敗は、手順と対象を添えて
// errors.Is で判定できる形（%w）で返す。配信に失敗したときも、手順を止めてエラーを返す。
func (c *Cluster) step(ctx context.Context, s Step, target string, fn func() error) error {
	if err := c.publish(ctx, domain.UIEventClusterProgress, ProgressEvent{Step: s, Target: target, Status: StatusStarted}); err != nil {
		return err
	}
	if err := fn(); err != nil {
		err = fmt.Errorf("%s %s: %w", s, target, err)
		if perr := c.publish(ctx, domain.UIEventClusterProgress, ProgressEvent{Step: s, Target: target, Status: StatusFailed, Error: err.Error()}); perr != nil {
			return fmt.Errorf("%w (and %w)", err, perr)
		}
		return err
	}
	return c.publish(ctx, domain.UIEventClusterProgress, ProgressEvent{Step: s, Target: target, Status: StatusSucceeded})
}

// RelayStates は、ComponentSupervisor の状態の変化を、domain.UIEventComponentState のイベントとして
// UI に配信し始める。購読を済ませてから戻るので、戻ったあとに起きた変化は取りこぼさない。
// ctx が終わるまで配信を続け、終わったら、それまでにたまった変化を配信しきってから、返すチャネルに
// 最初の配信のエラー（なければ nil）を1つ送って閉じる。配信に失敗しても、続く変化の配信は続ける。
func (c *Cluster) RelayStates(ctx context.Context) (<-chan error, error) {
	changes, err := c.supervisor.States(ctx)
	if err != nil {
		return nil, fmt.Errorf("subscribe component states: %w", err)
	}
	done := make(chan error, 1)
	// ctx が終わったあとも、たまった変化を配信しきるため、配信には取り消されない ctx を使う。
	publishCtx := context.WithoutCancel(ctx)
	go func() {
		defer close(done)
		var first error
		for change := range changes {
			err := c.publish(publishCtx, domain.UIEventComponentState, ComponentStateEvent{
				Component: string(change.Component),
				State:     string(change.State),
				Time:      change.Time,
				Reason:    change.Reason,
			})
			if err != nil && first == nil {
				first = err
			}
		}
		done <- first
	}()
	return done, nil
}
