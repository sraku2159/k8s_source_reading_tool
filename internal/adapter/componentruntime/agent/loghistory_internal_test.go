package agent

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// line は、基準の時刻から s 秒の、文が text の行。
func line(s int, text string) domain.LogLine {
	return domain.LogLine{Time: time.Unix(1700000000+int64(s), 0), Text: text}
}

func TestResubscribeSkipsReplayedLogs(t *testing.T) {
	type lines = []domain.LogLine
	for _, c := range []struct {
		name         string
		first, again lines // つなぎ直す前に流した行と、つなぎ直したあとのストリーム
		want         lines // つなぎ直したあとに届く行
	}{
		{
			name:  "nothing sent",
			again: lines{line(1, "a")},
			want:  lines{line(1, "a")},
		},
		{
			name:  "same text at the same time",
			first: lines{line(1, "a"), line(2, "b"), line(2, "b")},
			again: lines{line(1, "a"), line(2, "b"), line(2, "b"), line(2, "b"), line(2, "c"), line(3, "d")},
			want:  lines{line(2, "b"), line(2, "c"), line(3, "d")},
		},
		{
			name:  "clock went back before the break",
			first: lines{line(5, "a"), line(3, "b")},
			again: lines{line(5, "a"), line(3, "b"), line(4, "c")},
			want:  lines{line(4, "c")},
		},
		{
			name:  "clock went back after the break",
			first: lines{line(5, "a")},
			again: lines{line(5, "a"), line(3, "b")},
			want:  lines{line(3, "b")},
		},
		{
			// エージェントが古い行を捨てていて、流し済みの行の後ろの方だけが来る。
			name:  "agent dropped some of the sent lines",
			first: lines{line(1, "a"), line(2, "b"), line(3, "c")},
			again: lines{line(3, "c"), line(4, "d")},
			want:  lines{line(4, "d")},
		},
		{
			name:  "agent dropped some of the lines at the same time",
			first: lines{line(1, "a"), line(1, "a"), line(1, "a")},
			again: lines{line(1, "a"), line(1, "b"), line(2, "c")},
			want:  lines{line(1, "b"), line(2, "c")},
		},
		{
			// 流し済みの行がすべて捨てられていたら、来た行をすべて流す。
			name:  "agent dropped all of the sent lines",
			first: lines{line(1, "a"), line(2, "b")},
			again: lines{line(7, "x"), line(8, "y")},
			want:  lines{line(7, "x"), line(8, "y")},
		},
		{
			// エージェントが起動し直すと、ログは空から始まる。時計が戻っていても、行を落とさない。
			name:  "agent restarted and the clock went back",
			first: lines{line(5, "a"), line(6, "b")},
			again: lines{line(1, "x"), line(2, "y"), line(7, "z")},
			want:  lines{line(1, "x"), line(2, "y"), line(7, "z")},
		},
		{
			// 読み手が遅くてエージェントが流さなかった行（b）は、あとから流さない。
			name:  "a line lost before the break",
			first: lines{line(1, "a"), line(3, "c")},
			again: lines{line(1, "a"), line(2, "b"), line(3, "c"), line(4, "d")},
			want:  lines{line(4, "d")},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				again := func(context.Context) (<-chan domain.LogLine, error) { return feed(false, c.again...), nil }
				got := receive(t, feed(true, c.first...), again, &logHistory{})
				if want := slices.Concat(c.first, c.want); !slices.Equal(got, want) {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		})
	}
}

// 2回つなぎ直しても、1回目のあとに流した行まで捨てる。
func TestResubscribeSkipsReplayedLogsTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		all := []domain.LogLine{line(5, "a"), line(3, "b"), line(4, "c")}
		calls := 0
		again := func(context.Context) (<-chan domain.LogLine, error) {
			calls++
			return feed(calls == 1, all[:calls+1]...), nil
		}
		if got := receive(t, feed(true, all[0]), again, &logHistory{}); !slices.Equal(got, all) {
			t.Errorf("got %v, want %v", got, all)
		}
	})
}

// 覚えきれないほど流したあとも、エージェントが流し直す行をすべて見分ける。エージェントが起動し直していたら、時計が戻っていても
// 新しい行を捨てない。
func TestLogHistoryForgetsOldLines(t *testing.T) {
	const sent = 3 * logHistoryLines
	var h logHistory
	for i := range sent {
		h.add(line(i, "x"))
	}
	if n := len(h.lines); n < logHistoryLines || n > 2*logHistoryLines {
		t.Errorf("remembers %d lines, want %d to %d", n, logHistoryLines, 2*logHistoryLines)
	}
	replayed := h.replayed()
	for i := sent - logHistoryLines; i <= sent; i++ {
		if got, want := replayed(line(i, "x")), i < sent; got != want {
			t.Fatalf("replayed(line %d) = %v, want %v", i, got, want)
		}
	}
	if h.replayed()(line(-1, "after a restart")) {
		t.Error("a new line from a restarted agent counts as replayed")
	}
}
