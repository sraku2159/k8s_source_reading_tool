package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// Step は、実行環境の用意とクラスタの操作の手順の1つ。
type Step string

const (
	// Mac の側の用意（Provisioner）の手順。
	StepCreateMachine Step = "create-machine"
	StepInstallTool   Step = "install-tool"
	StepStartBackend  Step = "start-backend"
	StepExposeUI      Step = "expose-ui"

	// マシンの中のクラスタの操作（Cluster）の手順。
	StepResolveSource Step = "resolve-source"
	// StepReadDependency は、依存に従うソースの参照先を、依存元の依存の情報から読むこと。
	StepReadDependency Step = "read-dependency"
	StepFetchSource    Step = "fetch-source"
	StepGoVersion      Step = "go-version"
	StepBuild          Step = "build"
	// StepReuseBuild は、前に成功したビルドと同じ計画なので、ビルドを省いて前の結果を使うこと。
	StepReuseBuild Step = "reuse-build"
	StepStop       Step = "stop"
	StepResetData  Step = "reset-data"
	StepStart      Step = "start"
)

// Status は手順の進み具合。
type Status string

const (
	StatusStarted   Status = "started"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
)

// ProgressEvent は手順の進み具合。手順を始めたとき、終わったときに1つずつ出す。Cluster は
// domain.UIEventClusterProgress のイベントの Data として UI に配信する。
type ProgressEvent struct {
	Step Step `json:"step"`
	// Target は手順の対象（マシンの名前、ツールと版、参照先、コミット、コンポーネントの名前など）。
	Target string `json:"target,omitempty"`
	Status Status `json:"status"`
	// Error は失敗したときの理由。
	Error string `json:"error,omitempty"`
}

// ComponentStateEvent は、domain.UIEventComponentState のイベントの Data で、Cluster.Status が返す1行。
// 全体図の状態の表示に使う。
type ComponentStateEvent struct {
	Component string `json:"component"`
	// State は全体図に出す状態（domain.DisplayState）。ビルド中、ビルドの失敗も、ここに出る。
	State string `json:"state"`
	// Process はプロセスの状態、Build は最後のビルドの段階。詳細ページでの表示に使う。
	Process string `json:"process"`
	Build   string `json:"build"`
	// BuildError は、最後のビルドが失敗したときの原因の要約。詳しい原因はビルドのログで示す。
	BuildError string    `json:"buildError,omitempty"`
	Time       time.Time `json:"time"`
	Reason     string    `json:"reason,omitempty"`
}

func componentStateEvent(name domain.ComponentName, state domain.ComponentState, build domain.BuildStatus, at time.Time, reason string) ComponentStateEvent {
	return ComponentStateEvent{
		Component:  string(name),
		State:      string(domain.DisplayState(state, build)),
		Process:    string(state),
		Build:      string(build.Phase),
		BuildError: build.Reason,
		Time:       at,
		Reason:     reason,
	}
}

// runStep は、手順の始まりと終わりを report に渡しながら fn を実行する。fn の失敗は、手順と対象を添えて
// errors.Is で判定できる形（%w）で返す。report が失敗したら、fn の成否にかかわらず、その時点でエラーを返す
// （呼び出し側の操作も、そこで止まる）。
func runStep(report func(ProgressEvent) error, s Step, target string, fn func() error) error {
	if err := report(ProgressEvent{Step: s, Target: target, Status: StatusStarted}); err != nil {
		return err
	}
	if err := fn(); err != nil {
		err = fmt.Errorf("%s %s: %w", s, target, err)
		if rerr := report(ProgressEvent{Step: s, Target: target, Status: StatusFailed, Error: err.Error()}); rerr != nil {
			return fmt.Errorf("%w (and %w)", err, rerr)
		}
		return err
	}
	return report(ProgressEvent{Step: s, Target: target, Status: StatusSucceeded})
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

// step は、進み具合を UI に配信しながら fn を実行する（runStep）。
func (c *Cluster) step(ctx context.Context, s Step, target string, fn func() error) error {
	return runStep(func(e ProgressEvent) error {
		return c.publish(ctx, domain.UIEventClusterProgress, e)
	}, s, target, fn)
}

// Status は、すべてのコンポーネントの今の状態を、起動の順に返す。全体図のページを開いたとき（開き直したとき）に、
// RelayStates の配信を待たずに今の表示を出すために使う。操作の途中でも待たずに答える。
func (c *Cluster) Status(ctx context.Context) ([]ComponentStateEvent, error) {
	order, err := c.startOrder(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]ComponentStateEvent, 0, len(order))
	for _, name := range order {
		state, err := c.supervisor.State(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("state of %s: %w", name, err)
		}
		build, err := c.supervisor.LastBuild(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("last build of %s: %w", name, err)
		}
		out = append(out, componentStateEvent(name, state, build, now, ""))
	}
	return out, nil
}

// RelayStates は、ComponentSupervisor の状態の変化を、domain.UIEventComponentState のイベントとして
// UI に配信し始める。プロセスの状態だけでなく、ビルドの状態の変化も、全体図に出す状態（domain.DisplayState）に
// して流す。購読を済ませてから戻るので、戻ったあとに起きた変化は取りこぼさない。
// ctx が終わるまで配信を続ける。配信に失敗しても、続く変化の配信は続ける。ctx が終わったら、ComponentSupervisor が
// 購読を閉じるのを待って、返すチャネルに最初の配信のエラー（なければ nil）を1つ送って閉じる。ctx が終わったあとの
// 配信の失敗は数えない。配信には ctx をそのまま渡すので、Publish が ctx に従って戻る限り、ctx が終わったあと
// このゴルーチンも待ち続けずに終わる。
func (c *Cluster) RelayStates(ctx context.Context) (<-chan error, error) {
	changes, err := c.supervisor.States(ctx)
	if err != nil {
		return nil, fmt.Errorf("subscribe component states: %w", err)
	}
	done := make(chan error, 1)
	go func() {
		defer close(done)
		var first error
		for change := range changes {
			err := c.publish(ctx, domain.UIEventComponentState,
				componentStateEvent(change.Component, change.State, change.Build, change.Time, change.Reason))
			if err != nil && first == nil && ctx.Err() == nil {
				first = err
			}
		}
		done <- first
	}()
	return done, nil
}
