package usecase

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// GoalRevision は、読み手が読んだゴールのバージョン。値の形は GoalConcurrency が決める。使う側（画面の API、画面）は
// 中身を読んだり比べたりせず、読んだときの値をそのまま書き換えに添えて返す（docs/decisions/0031-goal-store.md の
// 「同じゴールを2つのタブから書き換えたとき」）。
type GoalRevision string

// GoalConcurrency は、同じゴールへの書き換えが重なったときの扱い。今は CASGoals（読んだときのバージョンと今のバージョンが違えば
// 書かない）だけで、競合を知らせずに重ねる実装（CRDT など）に替えるときは、これを満たす実装を Goals に渡す。
// Goals が排他を持って呼ぶので、実装は排他を持たなくてよい。
type GoalConcurrency interface {
	// Revision は、g を読んだ読み手に渡すバージョンを返す。
	Revision(g domain.Goal) GoalRevision
	// Merge は、base のバージョンを読んで作った proposed を、保存先の今の current に重ねたゴールを返す。重ねられないときは
	// domain.ErrConflict を包んで返す。引数のゴールは書き換えない。
	Merge(base GoalRevision, current, proposed domain.Goal) (domain.Goal, error)
}

// CASGoals は、読んだときのバージョンが今のバージョンと同じときだけ書き換える GoalConcurrency（楽観ロック）。バージョンは、UpdateGoal で
// 書き換える項目の中身から作るハッシュで、番号を保存先に残さない。そのため、ブレークポイントの場所（GoalBreakpoints が
// 書き換える）、スナップショット（Snapshotting と SnapshotCatalog が書き換える）、トレース（Goals.AddTrace が書き換える）、
// 観測する箇所（今のゴールで足す・外すと書き換える）、書き換えた時刻が変わってもバージョンは変わらず、ブレークポイントを置いたり、スナップショットを取ったり、データを送って記録したり
// したあとの保存が競合にならない。
// 中身が同じならバージョンも同じなので、書き換えて元に戻したゴールに古いバージョンで書いても、失われる書き換えはない。
type CASGoals struct{}

var _ GoalConcurrency = CASGoals{}

// Revision は GoalConcurrency.Revision を満たす。
func (CASGoals) Revision(g domain.Goal) GoalRevision {
	return contentRevision(g)
}

// Merge は GoalConcurrency.Merge を満たす。base が current のバージョンと違えば domain.ErrConflict を返し、同じなら proposed を返す。
func (CASGoals) Merge(base GoalRevision, current, proposed domain.Goal) (domain.Goal, error) {
	if base != contentRevision(current) {
		return domain.Goal{}, fmt.Errorf("goal %s was changed after revision %q was read: %w", current.ID, base, domain.ErrConflict)
	}
	return proposed.Clone(), nil
}

// contentRevision は、UpdateGoal で書き換える項目（ID、時刻、ブレークポイントの場所、スナップショット、トレース、観測する箇所を
// 除くすべて）から SHA-256 のハッシュを作る。
// 項目は長さを前に付けて並べるので、区切りの文字を含む中身でも別のゴールと同じ並びにならない。
// 空のスライスと nil は同じに扱う。閉じた時刻は UTC にそろえる（保存先によって time.Location が違うため）。
func contentRevision(g domain.Goal) GoalRevision {
	h := sha256.New()
	writeString(h, g.Title)
	writeString(h, g.Object)
	writeString(h, g.Note)
	writeString(h, g.Conclusion)
	writeString(h, closedAtText(g))
	writeCount(h, len(g.Subgoals))
	for _, s := range g.Subgoals {
		writeString(h, string(s.ID))
		writeString(h, s.Title)
		writeBool(h, s.Done)
		writeString(h, s.Note)
		writeString(h, string(s.Steps.Trace))
		writeString(h, string(s.Steps.From))
		writeString(h, string(s.Steps.To))
		writeCount(h, len(s.Steps.StepIDs))
		for _, id := range s.Steps.StepIDs {
			writeString(h, string(id))
		}
	}
	writeCount(h, len(g.StepNotes))
	for _, n := range g.StepNotes {
		writeString(h, string(n.Trace))
		writeString(h, string(n.Step))
		writeString(h, n.Note)
	}
	return GoalRevision(hex.EncodeToString(h.Sum(nil)))
}

func closedAtText(g domain.Goal) string {
	if !g.Closed() {
		return ""
	}
	return g.ClosedAt.UTC().Format("2006-01-02T15:04:05.999999999Z")
}

// hash.Hash の Write はエラーを返さない（hash パッケージの決まり）ので、戻り値を見ない。
func writeCount(h hash.Hash, n int) {
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(n)))
}

func writeString(h hash.Hash, s string) {
	writeCount(h, len(s))
	h.Write([]byte(s))
}

func writeBool(h hash.Hash, b bool) {
	if b {
		h.Write([]byte{1})
		return
	}
	h.Write([]byte{0})
}
