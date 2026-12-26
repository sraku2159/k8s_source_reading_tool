package port

import (
	"context"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// 拡張点: すべてのコンポーネントの同じ瞬間のスナップショット（コアダンプ）を取り、あとから開く
// （docs/decisions/0007-ebpf-main-tracing.md の「決めたこと」の4、docs/decisions/0011-snapshot-storage.md）。
// ダンプはコンポーネントの Box のデータディレクトリに置き、Box のエージェントが dlv core で開く。バックエンドでは、
// エージェントの API を呼ぶ実装を使い、一覧も Box に残っているものから作る。ダンプにはプロセスのメモリの中身（鍵やトークン）が入るので、
// トレースや送り出すデータには混ぜない。

// Snapshots は、スナップショットを取り、一覧し、開く。
type Snapshots interface {
	Snapshotter
	SnapshotStore
	SnapshotReader
}

// Snapshotter は、すべてのプロセスをまとめて止め、それぞれのダンプを取り、動かす。
type Snapshotter interface {
	// Take は、processes をすべて止めてからダンプを取り、すべて動かす。返すスナップショットは
	// domain.Snapshot.Validate を満たし、processes の1つごとに、同じ Component と PID のダンプを1つ持つ。
	// SnapshotStore.List と Get にすぐに現れる。
	// processes が空か、同じコンポーネントを2つ含むときは domain.ErrInvalidArgument を返す。
	// 1つでも取れなければ（存在しないプロセスには domain.ErrNotFound）、取れた分を消してエラーを返し、
	// スナップショットを残さない（そろわない瞬間を残さない）。どの場合も、止めたプロセスは必ず動かしてから戻る。
	Take(ctx context.Context, processes []domain.Process) (domain.Snapshot, error)
}

// SnapshotStore は、取ったスナップショットの一覧を返し、消す。
type SnapshotStore interface {
	// List は、スナップショットを TakenAt の新しいものから順に返す。
	List(ctx context.Context) ([]domain.Snapshot, error)
	// Get は1つのスナップショットを返す。知らない ID には domain.ErrNotFound を返す。
	Get(ctx context.Context, id domain.SnapshotID) (domain.Snapshot, error)
	// Delete は、ダンプのファイルを消し、一覧から除く。知らない ID には domain.ErrNotFound を返す。
	// 開いている SnapshotView があっても消す（開いているものは、そのあとの読み取りでエラーを返してよい）。
	Delete(ctx context.Context, id domain.SnapshotID) error
}

// SnapshotReader は、スナップショットの中の1つのコンポーネントのダンプを開く。
type SnapshotReader interface {
	// Open は、スナップショット id の component のダンプを開く。知らない ID、そのスナップショットにない
	// コンポーネント、ダンプのファイルが消えているときは domain.ErrNotFound を返す。
	Open(ctx context.Context, id domain.SnapshotID, component domain.ComponentName) (SnapshotView, error)
}

// SnapshotView は、開いた1つのダンプ。契約テストは RunSnapshotReader に含む。
type SnapshotView interface {
	// Goroutines は、ダンプを取った瞬間の goroutine の一覧を、ID の小さいものから順に返す。
	Goroutines(ctx context.Context) ([]domain.Goroutine, error)
	// Stack は、goroutine g のスタックと値を、DebugSession.Stack と同じ形で返す。depth が 0 ならすべてのフレーム。
	// 知らない goroutine には domain.ErrNotFound を返す。
	Stack(ctx context.Context, g domain.GoroutineID, depth int) ([]domain.Frame, []domain.FrameValues, error)
	// LoadValue は、まだ開いていない値の中身を開く。知らない参照には domain.ErrNotFound を返す。
	LoadValue(ctx context.Context, ref domain.ValueRef) (domain.Value, error)
	// Close はダンプを閉じる。2回目以降は何もしない。閉じたあとの読み取りは domain.ErrNotReady を返す。
	Close(ctx context.Context) error
}
