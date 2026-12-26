package usecase

import (
	"context"
	"time"
)

// PauseSource は、コンポーネントがブレークポイントで止まっていた時間を知らせる。*Breakpoints が満たす。Tracing が、止まって
// いた時間を、記録を自動で終える時間に数えないために使う（docs/decisions/0038-recording-while-paused.md）。
type PauseSource interface {
	// Pauses は、今までに止まっていた時間を返す。
	Pauses() Pauses
	// WatchPauses は、止まったか動き出したたびに知らせるチャネルを返す。通知を受けたときには、Pauses はもう新しい値を
	// 返す。受け取っていない通知は1つにまとめる。ctx が終わると閉じる。
	WatchPauses(ctx context.Context) <-chan struct{}
}

// Pauses は、1つでもコンポーネントがブレークポイントで止まっていた区間を合わせたもの。重なって止まっていた時間は1回だけ
// 数える。値で受け渡し、書き換えない。ゼロ値は、一度も止まっていないこと。
type Pauses struct {
	// total は、動き出して終わった区間の合計。
	total time.Duration
	// since は、今の区間が始まった時刻。止まっていなければゼロ値。
	since time.Time
	// resumed は、最後の区間が終わった時刻。
	resumed time.Time
}

// Change は、時刻 now に、止まっているコンポーネントがあるか（paused）が分かったあとの Pauses を返す。
func (p Pauses) Change(paused bool, now time.Time) Pauses {
	switch {
	case paused == p.Paused():
		return p
	case paused:
		p.since = now
		return p
	default:
		return Pauses{total: p.totalAt(now), resumed: now}
	}
}

// Paused は、今止まっているコンポーネントがあるかを返す。
func (p Pauses) Paused() bool { return !p.since.IsZero() }

// totalAt は、時刻 now までに止まっていた時間の合計を返す。
func (p Pauses) totalAt(now time.Time) time.Duration {
	if p.Paused() {
		return p.total + now.Sub(p.since)
	}
	return p.total
}

// moment は、時刻と、そのときまでに止まっていた時間の合計。
type moment struct {
	at     time.Time
	paused time.Duration
}

func (p Pauses) moment(now time.Time) moment { return moment{at: now, paused: p.totalAt(now)} }

// runningSince は、from から now までのうち、どのコンポーネントも止まっていなかった時間を返す。
func (p Pauses) runningSince(from moment, now time.Time) time.Duration {
	return now.Sub(from.at) - (p.totalAt(now) - from.paused)
}

// stopLimits は、記録を自動で終えるまでの時間。0 なら、その条件では終えない。
type stopLimits struct {
	quiet, max, grace time.Duration
}

// sessionCounts は、記録でアタッチしたものの数。
type sessionCounts struct {
	// attached は、今までにアタッチした数。live は、そのうちイベントが続いている数。
	attached, live int
	// lost は、イベントが終わったまま、アタッチし直していないコンポーネントの数。
	lost int
}

// recordingProgress は、記録を自動で終える時間を測り始めた時点。まだないものは nil。値で受け渡し、書き換えない。
type recordingProgress struct {
	started moment
	// active は、静かな時間を測り始める時点（最後のステップか、アタッチし直し）。最初のステップが届くまでは nil。
	active *moment
	// idle は、どのアタッチのイベントも終わった時点。イベントが続いているアタッチがあれば nil。
	idle *moment
	// restarting は、記録の途中に止まったあとで、起動し直しを待つコンポーネントがあると分かった時点。なければ nil。
	restarting *moment
	// sessions は、最後に分かったアタッチの数。
	sessions sessionCounts
}

// stepped は、ステップが届いたあとの recordingProgress を返す。
func (r recordingProgress) stepped(at moment) recordingProgress {
	r.active = &at
	return r
}

// follow は、アタッチの数が s だと分かったあとの recordingProgress を返す。起動し直しを待っているあいだにアタッチし直したら、
// ほかにまだ待つコンポーネントがあっても、静かな時間を測り直す。
//
// 一部のコンポーネントだけが終わったときは、記録の途中に止まったことがあれば起動し直しを待つ。止めているあいだにリースを
// 更新できなかったコンポーネントは、続きを実行したあとでリーダーを失って終わり、起動し直すまで続きの処理をしないため。
func (r recordingProgress) follow(s sessionCounts, at moment) recordingProgress {
	if (r.idle != nil || r.restarting != nil) && s.attached > r.sessions.attached && r.active != nil {
		r.active = &at
	}
	if s.lost > r.sessions.lost {
		r.restarting = nil // 新しく終わったコンポーネントのために、待つ時間を測り直す。
	}
	r.idle = keepSince(r.idle, s.attached > 0 && s.live == 0, at)
	r.restarting = keepSince(r.restarting, s.lost > 0 && at.paused > r.started.paused, at)
	r.sessions = s
	return r
}

// keepSince は、on が続いているあいだ、初めて on になった時点を返す。on でなければ nil。
func keepSince(since *moment, on bool, at moment) *moment {
	switch {
	case !on:
		return nil
	case since != nil:
		return since
	default:
		return &at
	}
}

// nextStop は、時刻 now から何も起きなければ、あとどれだけで、どの理由で記録を自動で終えるかを返す。止まっているコンポーネントが
// あるか、自動で終える条件がなければ false を返す。
//
// 止まっていた時間はどの条件にも数えない。静かな時間は、続きを実行したら初めから測る（続きの処理の最初のステップが届く前に
// 終えないため）。アタッチのイベントがすべて終わっているあいだは、静かな時間を測らずに grace だけ待つ。起動し直しを待つ
// コンポーネントがあるあいだは、静かな時間が過ぎても grace までは終えない。
func nextStop(l stopLimits, r recordingProgress, p Pauses, now time.Time) (reason StopReason, after time.Duration, ok bool) {
	if p.Paused() {
		return "", 0, false
	}
	consider := func(why StopReason, left time.Duration) {
		if left = max(left, 0); !ok || left < after {
			reason, after, ok = why, left, true
		}
	}
	if l.max > 0 {
		consider(StopMaxDuration, l.max-p.runningSince(r.started, now))
	}
	switch {
	case r.idle != nil:
		if l.grace > 0 {
			consider(StopTargetsEnded, l.grace-p.runningSince(*r.idle, now))
		}
	case r.active != nil && l.quiet > 0:
		from := r.active.at
		if p.resumed.After(from) {
			from = p.resumed
		}
		left := l.quiet - now.Sub(from)
		if r.restarting != nil {
			left = max(left, l.grace-p.runningSince(*r.restarting, now))
		}
		consider(StopQuiet, left)
	}
	return reason, after, ok
}

// neverPaused は、止まることのない PauseSource（ブレークポイントを組み立てていないとき）。
type neverPaused struct{}

func (neverPaused) Pauses() Pauses                              { return Pauses{} }
func (neverPaused) WatchPauses(context.Context) <-chan struct{} { return nil }
