package domain

import (
	"fmt"
	"time"
)

// CaptureID は、詳しく記録する関数の入口で取ったスナップショット（Capture）の ID。
type CaptureID string

// CaptureTarget は、スナップショットを取る関数と、1つのアタッチ（port.CaptureSession）でスナップショットを取る回数の上限
// （docs/decisions/0019-detailed-functions.md の「決めたこと」の2。関数ごとに最初の N 回）。
type CaptureTarget struct {
	// Function は関数のシンボル。Probe.Function と同じ決まり（ValidateFunctionSymbol）で書く。
	Function string
	// Limit はスナップショットを取る回数の上限。1以上。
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

// CapturePlan は、1つのプロセスでどの関数のスナップショットを取るか。
type CapturePlan struct {
	// Targets はスナップショットを取る関数。関数は重ねない。空ならスナップショットを取らない。
	Targets []CaptureTarget
	// MaxBytes は、このアタッチで取ったスナップショットの DiskUsage の合計の上限（バイト）。合計がこれ以上になったら、
	// それ以上はスナップショットを取らない（1つぶん超えることはある）。0 は上限なし。ディスクの合計の上限から、今残している
	// スナップショットの分（CaptureDiskUsage）を引いた値を、呼び出し側が渡す（0019 の「決めたこと」の2）。一緒に残す
	// バイナリは数えないので、新しいビルドで取ると、バイナリ1つ分だけ超えることがある。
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

// Capture は、詳しく記録する関数の入口に当たったスレッドだけを止めて取った、1つのプロセスのスナップショット
// （0019 の案G）。持つのは目録だけで、中身（メモリ）はコンポーネントのコンテナのデータディレクトリにある。
// スナップショットにはプロセスのメモリの中身（鍵やトークン）が入るので、トレースや送り出すデータには混ぜない。
type Capture struct {
	ID        CaptureID
	Component ComponentName
	// PID は、スナップショットを取ったプロセス（子プロセスではなく元のプロセス）の、コンテナの中の PID。
	PID      int
	Function string
	// Goroutine は、入口に当たった goroutine。トレースのステップ（同じコンポーネント、関数、goroutine）と結びつける。
	Goroutine GoroutineID
	// At は、入口に当たった時刻。
	At time.Time
	// Paused は、当たったスレッドが止まっていた時間。ほかのスレッドは止まらない。
	Paused time.Duration
	// DiskUsage は、スナップショットのファイルがディスクで実際に使っている大きさ（バイト）。分からなければ 0。開くのに使う
	// バイナリは含まない（BinaryDiskUsage）。
	DiskUsage int64
	// Binary は、一緒に残したバイナリのファイルを、同じコンポーネントのスナップショットの中で見分ける名前。同じビルドの
	// プロセスから取ったものは、1つのファイルを共有するので同じになる。共有しているか分からなければ空。
	Binary string
	// BinaryDiskUsage は、一緒に残したバイナリがディスクで使っている大きさ（バイト）。Binary が同じなら、合わせて1つ分しか
	// 使わない（合計は CaptureDiskUsage で出す）。残していないか、分からなければ 0。
	BinaryDiskUsage int64
	// Missing は、取ったときのバイナリが残っておらず、開けないこと。
	Missing bool
}

// CaptureDiskUsage は、captures がディスクで使っている大きさの合計を返す。スナップショットのファイルと、残したバイナリの和で、
// 同じコンポーネントで Binary が同じものは、バイナリを1回だけ数える（純粋な関数）。
func CaptureDiskUsage(captures []Capture) int64 {
	type binary struct {
		component ComponentName
		name      string
	}
	counted := map[binary]bool{}
	var sum int64
	for _, c := range captures {
		sum += c.DiskUsage
		b := binary{component: c.Component, name: c.Binary}
		if c.Binary == "" || !counted[b] {
			sum += c.BinaryDiskUsage
		}
		counted[b] = true
	}
	return sum
}

// CaptureEventKind は、port.CaptureSession が知らせることの種類。
type CaptureEventKind string

const (
	// CaptureTaken は、スナップショットを取ったこと。CaptureEvent.Capture を持つ。
	CaptureTaken CaptureEventKind = "taken"
	// CaptureSkipped は、入口に当たったがスナップショットを取らなかったこと。CaptureEvent.Function と Reason を持つ。
	CaptureSkipped CaptureEventKind = "skipped"
	// CapturePaused は、スナップショットを取るのを止めたこと（ブレークポイントで見るために Delve を付けるあいだなど）。
	// CaptureResumed までのあいだに当たっても、CaptureTaken も CaptureSkipped も届かない。
	CapturePaused CaptureEventKind = "paused"
	// CaptureResumed は、スナップショットを取るのを再開したこと。
	CaptureResumed CaptureEventKind = "resumed"
)

// CaptureSkipReason は、スナップショットを取らなかった理由。
type CaptureSkipReason string

const (
	// CaptureOverBudget は、CapturePlan.MaxBytes に達していたこと。
	CaptureOverBudget CaptureSkipReason = "over-budget"
	// CaptureBusy は、前のスナップショットを処理している途中で、受信側の処理が追いつかなかったこと。
	CaptureBusy CaptureSkipReason = "busy"
	// CaptureFailed は、スナップショットを作れなかったこと。CaptureEvent.Err に理由を書く。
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

// CaptureMark は、トレースを記録している途中に取ったスナップショットのマーク（docs/decisions/0019-detailed-functions.md の案G）。
// スナップショットの中身はコンポーネントのコンテナにあり（port.CaptureStore）、マークは ID で指す。トレースを人に渡したときにも、
// どの呼び出しで取ったかが分かるように、関数と goroutine と時刻を持つ。
type CaptureMark struct {
	Capture   CaptureID
	Component ComponentName
	Function  string
	Goroutine GoroutineID
	At        time.Time
	Paused    time.Duration
	// Step は、スナップショットと同じ呼び出しを観測したステップ（LinkCaptureStep）。見つからなければ空。
	Step StepID
}

// CaptureDeletionReason は、関数の入口のスナップショットを消した理由。
type CaptureDeletionReason string

const (
	// CaptureDeletedForSpace は、記録を始める前に、置き場所の上限に足りるまで古いものから消したこと
	// （docs/decisions/0033-capture-space.md の「2. 消すもの」）。
	CaptureDeletedForSpace CaptureDeletionReason = "space"
)

// CaptureDeletion は、トレースのマーク（CaptureMark）が指すスナップショットを消した記録。マークはトレースが完了した
// ときに決まり、あとから書き換えないので、消したことはマークとは別に残す（port.TraceStore.AppendCaptureDeletion）。
type CaptureDeletion struct {
	Capture CaptureID
	At      time.Time
	Reason  CaptureDeletionReason
}

// CaptureSkipMark は、詳しく記録する関数の入口に当たったがスナップショットを取らなかったマーク。
type CaptureSkipMark struct {
	Component ComponentName
	Function  string
	Goroutine GoroutineID
	At        time.Time
	Reason    CaptureSkipReason
	// Step は、同じ呼び出しを観測したステップ（LinkCaptureStep）。見つからなければ空。
	Step StepID
}

// CaptureStepWindow は、スナップショットとステップを同じ呼び出しとみなす時刻の差の上限。スナップショットの時刻（ヘルパーが当たりを
// 受け取った時刻）とステップの時刻（eBPF のイベントの時刻）は、同じ入口でも数ミリ秒ずれる。
const CaptureStepWindow = 50 * time.Millisecond

// LinkCaptureStep は、コンポーネント c の goroutine g が関数 fn の入口に時刻 at に当たったのと同じ呼び出しを
// 観測したステップを、steps から選んで返す。コンポーネント、関数、goroutine が同じで、時刻の差が
// CaptureStepWindow 以内のステップのうち、差がいちばん小さいもの（同じなら先のもの）。なければ空。
func LinkCaptureStep(steps []Step, c ComponentName, fn string, g GoroutineID, at time.Time) StepID {
	var best StepID
	bestDiff := CaptureStepWindow + 1
	for _, s := range steps {
		if s.Component != c || s.Function != fn || s.Goroutine != g {
			continue
		}
		d := s.Time.Sub(at).Abs()
		if d <= CaptureStepWindow && d < bestDiff {
			best, bestDiff = s.ID, d
		}
	}
	return best
}
