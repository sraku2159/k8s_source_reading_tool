package correlate

import (
	"strconv"

	"kaidoku-dev/experiments/scheduler-queue/internal/event"
	"kaidoku-dev/experiments/scheduler-queue/internal/schedlog"
)

// 関連付けを、関連付けに使わなかった観測で確かめる。名前の検査（Trace.NameMismatch）は UID と同じオブジェクトから
// 読んだ名前を比べるので、関連付けの誤りを見つけられない。ここの検査は、UID の代わりに別の値で数える。

// CountCheck は、Pod ごとの試行の数と binding の POST を送った数を、tracepoint（UID でまとめたもの）と
// kube-scheduler のログ（pod="namespace/name" でまとめたもの）で比べた結果。
type CountCheck struct {
	// Checked は比べた Pod の数。
	Checked int
	// Mismatched は数が食い違った Pod の名前。
	Mismatched []string
}

// CompareWithLog は、トレースごとに、スケジューリングの試行（scheduleOnePod があればその数、なければ qPop の数）と
// binderBind の数を、ログの「Attempting to schedule pod」と「Attempting to bind pod to node」の行の数と比べる。
// ログの行は UID を持たず、名前でまとめるので、tracepoint を UID で誤ってほかの Pod にまとめれば、両方の Pod で
// 数が食い違う。同じ数のステップが入れ替わった場合は見つけられない。
func CompareWithLog(ts []Trace, lines []schedlog.Line) CountCheck {
	type count struct{ attempts, binds int }
	logs := map[string]*count{}
	for _, ln := range lines {
		c := logs[ln.Pod]
		if c == nil {
			c = &count{}
			logs[ln.Pod] = c
		}
		switch ln.Message {
		case MsgAttemptSchedule:
			c.attempts++
		case MsgAttemptBind:
			c.binds++
		}
	}
	var res CountCheck
	for _, t := range ts {
		pops, ones, binds := 0, 0, 0
		for _, s := range t.Steps {
			if s.Event == nil {
				continue
			}
			switch s.Event.Point {
			case PointPop:
				pops++
			case PointScheduleOne:
				ones++
			case PointBind:
				binds++
			}
		}
		attempts := pops
		if ones > 0 {
			attempts = ones
		}
		res.Checked++
		want := logs[t.Pod.Namespace+"/"+t.Pod.Name]
		if want == nil || want.attempts != attempts || want.binds != binds {
			res.Mismatched = append(res.Mismatched, t.Pod.Name)
		}
	}
	return res
}

// ParentCheck は、binding cycle のステップの runtime.curg.parentGoid が、同じトレースで binding cycle の前に
// その Pod をスケジューリングした goroutine（binding cycle の外の、直前のステップの goroutine）の ID と一致した数を返す。
// ScheduleOne の goroutine はすべての Pod で1つなので、この一致は Pod を区別しない。binding cycle の goroutine が
// スケジューリングの goroutine から起きたことを示す。
func ParentCheck(ts []Trace) (matched, total int) {
	for _, t := range ts {
		var sched int64 = -1
		for _, s := range t.Steps {
			ev := s.Event
			if ev == nil {
				continue
			}
			if !inBindingCycle(ev) {
				sched = ev.GID
				continue
			}
			total++
			if p, err := strconv.ParseInt(ev.Vars["runtime.curg.parentGoid"], 10, 64); err == nil && p == sched {
				matched++
			}
		}
	}
	return matched, total
}

// BindingCycleGoroutines は、UID を使わずに、binding cycle の goroutine（最初の関数が runBindingCycle）の ID の
// 種類を数える。binding cycle は Pod ごとに1つの goroutine で動くので、binding の POST の数と比べられる。
func BindingCycleGoroutines(evs []event.Event) int {
	gids := map[int64]bool{}
	for i := range evs {
		if inBindingCycle(&evs[i]) {
			gids[evs[i].GID] = true
		}
	}
	return len(gids)
}
