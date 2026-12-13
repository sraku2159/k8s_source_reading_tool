package domain

import (
	"fmt"
	"time"
)

// CaptureID は、詳しく記録する関数の入口で取った写し（Capture）の ID。
type CaptureID string

// CaptureTarget は、写す関数と、1つの取り付け（port.CaptureSession）で写す回数の上限
// （docs/decisions/0019-detailed-functions.md の「決めたこと」の2。関数ごとに最初の N 回）。
type CaptureTarget struct {
	// Function は関数のシンボル。Probe.Function と同じ決まり（ValidateFunctionSymbol）で書く。
	Function string
	// Limit は写す回数の上限。1以上。
	Limit int
}

// Validate は、関数のシンボルが ValidateFunctionSymbol を満たし、Limit が1以上かを確かめる。満たさなければ
// ErrInvalidArgument を包んで返す。
func (t CaptureTarget) Validate() error {
	if err := ValidateFunctionSymbol(t.Function); err != nil {
		return fmt.Errorf("capture target: %w", err)
	}
	if t.Limit < 1 {
		return fmt.Errorf("capture target %s: limit %d must be at least 1: %w", t.Function, t.Limit, ErrInvalidArgument)
	}
	return nil
}

// CapturePlan は、1つのプロセスで何を写すか。
type CapturePlan struct {
	// Targets は写す関数。関数は重ねない。空なら何も写さない。
	Targets []CaptureTarget
	// MaxBytes は、この取り付けで写したものの DiskUsage の合計の上限（バイト）。合計がこれ以上になったら、
	// それ以上は写さない（1つぶん超えることはある）。0 は上限なし。ディスクの合計の上限から、今残している
	// 写しの分を引いた値を、呼び出し側が渡す（0019 の「決めたこと」の2）。
	MaxBytes int64
}

// Validate は、Targets がそれぞれ Validate を満たし、関数が重ならず、MaxBytes が負でないかを確かめる。
func (p CapturePlan) Validate() error {
	seen := map[string]bool{}
	for _, t := range p.Targets {
		if err := t.Validate(); err != nil {
			return err
		}
		if seen[t.Function] {
			return fmt.Errorf("capture plan: function %s appears twice: %w", t.Function, ErrInvalidArgument)
		}
		seen[t.Function] = true
	}
	if p.MaxBytes < 0 {
		return fmt.Errorf("capture plan: max bytes %d is negative: %w", p.MaxBytes, ErrInvalidArgument)
	}
	return nil
}

// Capture は、詳しく記録する関数の入口に当たったスレッドだけを止めて取った、1つのプロセスの写し
// （0019 の案G）。持つのは目録だけで、中身（メモリ）はコンポーネントのコンテナのデータ置き場にある。
// 写しにはプロセスのメモリの中身（鍵やトークン）が入るので、トレースや送り出すデータには混ぜない。
type Capture struct {
	ID        CaptureID
	Component ComponentName
	// PID は、写したプロセス（写しではなく元のプロセス）の、コンテナの中の PID。
	PID      int
	Function string
	// Goroutine は、入口に当たった goroutine。トレースのステップ（同じコンポーネント、関数、goroutine）と結びつける。
	Goroutine GoroutineID
	// At は、入口に当たった時刻。
	At time.Time
	// Paused は、当たったスレッドが止まっていた時間。ほかのスレッドは止まらない。
	Paused time.Duration
	// DiskUsage は、写しのファイルがディスクで実際に使っている大きさ（バイト）。分からなければ 0。
	DiskUsage int64
}

// CaptureEventKind は、port.CaptureSession が知らせることの種類。
type CaptureEventKind string

const (
	// CaptureTaken は、写しを取ったこと。CaptureEvent.Capture を持つ。
	CaptureTaken CaptureEventKind = "taken"
	// CaptureSkipped は、入口に当たったが写さなかったこと。CaptureEvent.Function と Reason を持つ。
	CaptureSkipped CaptureEventKind = "skipped"
	// CapturePaused は、写すのを止めたこと（ブレークポイントで見るために Delve を付けるあいだなど）。
	// CaptureResumed までのあいだに当たっても、写しも CaptureSkipped も届かない。
	CapturePaused CaptureEventKind = "paused"
	// CaptureResumed は、写すのを再開したこと。
	CaptureResumed CaptureEventKind = "resumed"
)

// CaptureSkipReason は、写さなかった理由。
type CaptureSkipReason string

const (
	// CaptureOverBudget は、CapturePlan.MaxBytes に達していたこと。
	CaptureOverBudget CaptureSkipReason = "over-budget"
	// CaptureBusy は、前の写しを処理している途中で、受け手が追いつかなかったこと。
	CaptureBusy CaptureSkipReason = "busy"
	// CaptureFailed は、写しを作れなかったこと。CaptureEvent.Err に理由を書く。
	CaptureFailed CaptureSkipReason = "failed"
)

// CaptureEvent は、port.CaptureSession が知らせる1つのこと。Limit に達したあとの当たりは知らせない
// （上限に達した関数は、もう止めない）。
type CaptureEvent struct {
	Kind CaptureEventKind
	At   time.Time
	// Capture は Kind が CaptureTaken のときだけ持つ。
	Capture Capture
	// Function、Goroutine、Reason、Err は Kind が CaptureSkipped のときだけ持つ。Err は人が読む説明。
	Function  string
	Goroutine GoroutineID
	Reason    CaptureSkipReason
	Err       string
}
