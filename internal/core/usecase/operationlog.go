package usecase

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// maxOperationLines は、OperationLog が残す行数の上限。git の途中の進み具合はログに残さないので、1回の起動のログは100行ほどになる。画面は
// 読むたびにすべての行を受け取る。外のファイルの定義でコンポーネントを増やしても応答が大きくなりすぎないように、上限を決める。
const maxOperationLines = 500

// OperationLog は、最後に始めたクラスタの操作の、いまの手順とログ。操作の途中で画面を開き直しても同じ内容を出せるように保存しておく。
// 手順は Cluster が、コマンドの出力はソースを取得する実装が、操作の始まりと終わりは操作の要求を受けた API の実装が記録する。メモリだけに
// 保存し、次の操作を始めると消す。ゼロ値では使えない（NewOperationLog で作る）。
type OperationLog struct {
	now func() time.Time

	mu   sync.Mutex
	view OperationView
	// ended は、進行中の操作が終わると閉じる。進行中の操作がなければ nil。
	ended chan struct{}
	// stepAt は、いまの手順を始めた時刻。outputAt は、その手順で最後に出力が届いた時刻。
	stepAt, outputAt time.Time
}

// OperationView は、ある時点の OperationLog。
type OperationView struct {
	// Operation は、操作の名前（start など）。まだ何も始めていなければ空。
	Operation string
	// Running は、その操作が終わっていないこと。
	Running bool
	// Step は、いまの手順。実行中の手順がなければ nil。
	Step *OperationStep
	// Lines は、ログの行を古い順に並べたもの。
	Lines []OperationLine
	// Dropped は、maxOperationLines を超えたので消した古い行の数。
	Dropped int
}

// OperationStep は、いまの手順の経過時間と、手順の中で動いているコマンドの最後の出力。
type OperationStep struct {
	Progress ProgressEvent
	// Elapsed は、手順を始めてからの時間。
	Elapsed time.Duration
	// Output は、この手順で最後に届いた進み具合の行。進み具合の行が届いていなければ、最後に届いた行。1行も届いていなければ nil。
	Output *domain.CommandOutput
	// Idle は、最後に出力が届いてからの時間。Output が nil なら 0。
	Idle time.Duration
}

// OperationLine は、ログの1行。手順の進み具合か、コマンドの出力のどちらか。
type OperationLine struct {
	Time time.Time
	// Progress は、手順を始めたことか、終えたこと。コマンドの出力の行なら nil。
	Progress *ProgressEvent
	// Text は、コマンドの出力の1行。
	Text string
}

// NewOperationLog は、空の OperationLog を返す。now は、いまの時刻を返す関数。
func NewOperationLog(now func() time.Time) *OperationLog { return &OperationLog{now: now} }

// Begin は、操作 operation を始めたことを記録し、前の操作のログを消す。
func (l *OperationLog) Begin(operation string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.view = OperationView{Operation: operation, Running: true}
	if l.ended == nil {
		l.ended = make(chan struct{})
	}
}

// End は、操作が終わったことを記録する。ログは、次の操作を始めるまで残す。
func (l *OperationLog) End() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.view.Running, l.view.Step = false, nil
	if l.ended != nil {
		close(l.ended)
		l.ended = nil
	}
}

// WaitEnd は、進行中の操作が終わるまで待つ。進行中の操作がなければ、すぐに戻る。先に ctx が終わったら、そのエラーを返す。
func (l *OperationLog) WaitEnd(ctx context.Context) error {
	l.mu.Lock()
	ended := l.ended
	l.mu.Unlock()
	if ended == nil {
		return ctx.Err()
	}
	select {
	case <-ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Step は、手順の進み具合 e を記録する。
func (l *OperationLog) Step(e ProgressEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.now()
	l.view.Step = nil
	if e.Status == StatusStarted {
		l.view.Step = &OperationStep{Progress: e}
		l.stepAt = at
	}
	l.add(OperationLine{Time: at, Progress: &e})
}

// Output は、いまの手順で動いているコマンドの出力 o を記録する。実行中の手順がなければ、ログの行だけを足す。進み具合を
// 受け取ったあとに警告などの行が届いても、OperationStep.Output は最後の進み具合のままにする。
func (l *OperationLog) Output(o domain.CommandOutput) {
	l.mu.Lock()
	defer l.mu.Unlock()
	at := l.now()
	if s := l.view.Step; s != nil {
		if o.Phase != "" || s.Output == nil || s.Output.Phase == "" {
			s.Output = &o
		}
		l.outputAt = at
	}
	if !o.Transient {
		l.add(OperationLine{Time: at, Text: o.Text})
	}
}

// add は、ログに行を足す。l.mu をロックしてから呼ぶ。
func (l *OperationLog) add(line OperationLine) {
	l.view.Lines = append(l.view.Lines, line)
	if over := len(l.view.Lines) - maxOperationLines; over > 0 {
		l.view.Lines = slices.Delete(l.view.Lines, 0, over)
		l.view.Dropped += over
	}
}

// View は、いまの手順とログを返す。返した値を書き換えても OperationLog の中身は変わらない。
func (l *OperationLog) View() OperationView {
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.view
	v.Lines = slices.Clone(v.Lines)
	if v.Step != nil {
		s := *v.Step
		at := l.now()
		s.Elapsed = at.Sub(l.stepAt)
		if s.Output != nil {
			s.Idle = at.Sub(l.outputAt)
		}
		v.Step = &s
	}
	return v
}
