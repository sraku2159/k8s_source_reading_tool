package agent

import (
	"slices"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// logHistoryLines は、logHistory が覚えておく行数。エージェントが残していて流し直す行数（1万行）以上にすると、時計が戻った
// ログでも、流し直された行をすべて見分けられる。
const logHistoryLines = 10000

// logHistory は、流したログの行を新しい順に logHistoryLines 行以上覚え、求め直した流れの中で流し済みの行を見分ける。
// ゼロ値で使える。
//
// エージェントは、残しているログ（起動してからのログの、新しい方の続き）を初めから流し、そのまま新しい行を流す。行の番号は
// 付かないので、流し済みの行との重なりで続きを決める。時計は戻ることがあるので、行の時刻の前後では決めない（#950）。
//   - 流し済みの行（時刻と文が同じ行）は捨てる。同じ時刻に同じ文が何度も出たときは、流した回数まで捨てる。
//   - 流し済みの行が1行でも来たら、最後に流した行もその先に必ず来る（エージェントは古い行から捨てるので）。そこまでの
//     知らない行は、読み手が遅くてエージェントが流さなかった行で、あとから流すと順番が入れ替わるので捨てる。
//   - 流し済みの行が1行も来なければ、すべて流す。エージェントが起動し直してログが空から始まったか、切れているあいだに
//     流し済みの行がすべて古くなって捨てられた場合で、捨てられた行は流せない。
type logHistory struct {
	lines []domain.LogLine
	// dropped は、覚えきれずに忘れた行があるか。
	dropped bool
}

// lineKey は、行を見分ける値。
type lineKey struct {
	nanos int64
	text  string
}

func keyOf(l domain.LogLine) lineKey { return lineKey{nanos: l.Time.UnixNano(), text: l.Text} }

// add は history を満たす。
func (h *logHistory) add(l domain.LogLine) {
	h.lines = append(h.lines, l)
	// 毎回詰め直さず、2倍にたまったら新しい logHistoryLines 行だけにする。
	if len(h.lines) > 2*logHistoryLines {
		h.lines = slices.Clone(h.lines[len(h.lines)-logHistoryLines:])
		h.dropped = true
	}
}

// replayed は history を満たす。
func (h *logHistory) replayed() func(domain.LogLine) bool {
	if len(h.lines) == 0 {
		return func(domain.LogLine) bool { return false }
	}
	left := make(map[lineKey]int, len(h.lines))
	for _, l := range h.lines {
		left[keyOf(l)]++
	}
	last := keyOf(h.lines[len(h.lines)-1])
	// 忘れた行かどうかは、時刻で決めるしかない。
	var forgotten time.Time
	if h.dropped {
		forgotten = h.lines[0].Time
	}
	overlap, reached := false, false // 流し済みの行が来たか、最後に流した行まで来たか
	return func(l domain.LogLine) bool {
		k := keyOf(l)
		if left[k] > 0 {
			left[k]--
			overlap = true
			reached = reached || k == last
			return true
		}
		if overlap {
			return !reached
		}
		return l.Time.Before(forgotten)
	}
}
