package usecase

import (
	"slices"
	"sync"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// maxOperationLines は、OperationLog が残す行の数。git の進み具合は書き換わる行で届き、ログには残らないので、1回の起動は100行ほどに
// 収まる。画面は読むたびに全部を受け取るので、外の定義でコンポーネントを増やしても大きくなりすぎないように止める。
const maxOperationLines = 500

// OperationLog は、最後に始めたクラスタの操作の、いまの手順とログ。画面が、操作の途中で開き直しても同じものを出せるように覚えておく。
// 記録するのは Cluster（手順）、ソースの取得の実装（コマンドの出力）、操作を受け付けた側（始まりと終わり）。メモリだけに置き、次の操作を
// 始めると消す。ゼロ値では使えない（NewOperationLog で作る）。
type OperationLog struct {
	now func() time.Time

	mu   sync.Mutex
	view OperationView
	// stepAt は、いまの手順を始めた時刻。outputAt は、その手順で最後に出力が届いた時刻。
	stepAt, outputAt time.Time
}

// OperationView は、ある時点の OperationLog。
type OperationView struct {
	// Operation は、操作の名前（start など）。まだ何も始めていなければ空。
	Operation string
	// Running は、その操作が終わっていないこと。
	Running bool
	// Step は、いまの手順。手順の途中でなければ nil。
	Step *OperationStep
	// Lines は、古い順のログ。
	Lines []OperationLine
	// Dropped は、行が多すぎて捨てた古い行の数。
	Dropped int
}

// OperationStep は、いまの手順と、その中で動いているコマンドの様子。
type OperationStep struct {
	Progress ProgressEvent
	// Elapsed は、手順を始めてからの時間。
	Elapsed time.Duration
	// Output は、この手順で最後に届いた進み具合か、それがなければ最後の行。何も届いていなければ nil。
	Output *domain.CommandOutput
	// Idle は、最後に出力が届いてからの時間。Output が nil なら 0。
	Idle time.Duration
}

// OperationLine は、ログの1行。手順の進み具合か、コマンドの出力のどちらか。
type OperationLine struct {
	Time time.Time
	// Progress は、手順の始まりか終わり。コマンドの出力なら nil。
	Progress *ProgressEvent
	// Text は、コマンドの出力。
	Text string
}

// NewOperationLog は、時刻を now で読む OperationLog を返す。
func NewOperationLog(now func() time.Time) *OperationLog { return &OperationLog{now: now} }

// Begin は、操作 operation を始めたことを記録し、前の操作のログを消す。
func (l *OperationLog) Begin(operation string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.view = OperationView{Operation: operation, Running: true}
}

// End は、操作が終わったことを記録する。ログは、次の操作を始めるまで残す。
func (l *OperationLog) End() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.view.Running, l.view.Step = false, nil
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

// Output は、いまの手順で動いているコマンドの出力 o を記録する。手順の途中でなければ、行だけを残す。進み具合でない行（警告など）が
// 途中に入っても、いまの様子は、前に届いた進み具合のままにする。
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

// add は行を足す。l.mu を持って呼ぶ。
func (l *OperationLog) add(line OperationLine) {
	l.view.Lines = append(l.view.Lines, line)
	if over := len(l.view.Lines) - maxOperationLines; over > 0 {
		l.view.Lines = slices.Delete(l.view.Lines, 0, over)
		l.view.Dropped += over
	}
}

// View は、いまの手順とログを返す。返した値を書き換えても OperationLog には響かない。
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
