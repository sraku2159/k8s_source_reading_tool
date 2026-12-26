package domain

import (
	"fmt"
	"time"
)

// SnapshotID はスナップショットの ID。
type SnapshotID string

// Snapshot は、すべてのコンポーネントの同じ瞬間のコアダンプ（docs/decisions/0011-snapshot-storage.md）。
// 持つのは目録だけで、ダンプの中身（メモリ）は持たない。ダンプはコンポーネントの Box のデータディレクトリにある。
type Snapshot struct {
	ID SnapshotID
	// TakenAt は、プロセスを止めた時刻。
	TakenAt time.Time
	// Paused は、プロセスを止めていた時間（最初に止めてから最後に動かすまで）。
	Paused time.Duration
	// Dumps は、コンポーネントごとのダンプ。1つのコンポーネントに1つ。
	Dumps []ComponentDump
	// Recovered は、取り終えたときの目録が残っていないので、残っているダンプのファイルから組み立てたこと。TakenAt は
	// ファイルの時刻、Paused と Dumps の PID は 0（分からない）になる。どのコンポーネントを取ったかの記録もないので、
	// 消えたダンプがあっても分からない。Dumps が空のこともある（取る途中で終わったもの）。
	Recovered bool
}

// ComponentDump は、1つのコンポーネントのダンプ。
type ComponentDump struct {
	Component ComponentName
	// PID は、ダンプを取ったプロセスの、Box の中の PID。
	PID int
	// Size は、ダンプのファイルの見かけの大きさ（バイト、st_size）。コアダンプは疎なファイルで、Go が予約した
	// まだ使っていない領域を含むので、ディスクの使用よりずっと大きい（実験 0016 で約12倍）。
	Size int64
	// DiskUsage は、ダンプのファイルがディスクで実際に使っている大きさ（バイト、st_blocks × 512）。Box のディスクを
	// どれだけ使うかや、消すかどうかを見せるときはこちらを使う。分からなければ 0。
	DiskUsage int64
	// Missing は、ダンプのファイルか、一緒に置いたバイナリの複製が見つからず、開けないこと。
	Missing bool
}

// Dump は、component のダンプを返す。なければ false。
func (s Snapshot) Dump(component ComponentName) (ComponentDump, bool) {
	for _, d := range s.Dumps {
		if d.Component == component {
			return d, true
		}
	}
	return ComponentDump{}, false
}

// Validate は、スナップショットの目録の決まりを確かめる。ID と時刻があり、ダンプが1つ以上あり、
// 同じコンポーネントのダンプが2つないこと。
func (s Snapshot) Validate() error {
	if s.ID == "" {
		return fmt.Errorf("%w: snapshot ID is empty", ErrInvalidArgument)
	}
	if s.TakenAt.IsZero() {
		return fmt.Errorf("%w: snapshot %s has no time", ErrInvalidArgument, s.ID)
	}
	if s.Paused < 0 {
		return fmt.Errorf("%w: snapshot %s has a negative pause", ErrInvalidArgument, s.ID)
	}
	if len(s.Dumps) == 0 {
		return fmt.Errorf("%w: snapshot %s has no dumps", ErrInvalidArgument, s.ID)
	}
	seen := map[ComponentName]bool{}
	for _, d := range s.Dumps {
		if d.Component == "" {
			return fmt.Errorf("%w: snapshot %s has a dump without a component", ErrInvalidArgument, s.ID)
		}
		if seen[d.Component] {
			return fmt.Errorf("%w: snapshot %s has two dumps of %s", ErrInvalidArgument, s.ID, d.Component)
		}
		seen[d.Component] = true
	}
	return nil
}

// Goroutine は、スナップショットの中の goroutine の1つ。
type Goroutine struct {
	ID GoroutineID
	// Current は、いまいる位置。ランタイムの中にいるときは、そこを呼んだ自分たちのコードの位置にする。
	Current Frame
	// Start は、goroutine を始めた関数。
	Start string
}
