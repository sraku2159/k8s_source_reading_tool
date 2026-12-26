package usecase

import (
	"testing"
	"time"
)

var autoStopOrigin = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

func atSecond(s float64) time.Time {
	return autoStopOrigin.Add(time.Duration(s * float64(time.Second)))
}

// pausedDuring は、spans（始まりと終わりの秒）のあいだ止まっていた Pauses を返す。終わりが負なら、まだ止まっている。
func pausedDuring(spans ...[2]float64) Pauses {
	var p Pauses
	for _, s := range spans {
		p = p.Change(true, atSecond(s[0]))
		if s[1] >= 0 {
			p = p.Change(false, atSecond(s[1]))
		}
	}
	return p
}

// TestPausesCountsOverlapsOnce は、2つ目のコンポーネントが止まっても数え直さず、最後の1つが動き出すまでを1回だけ数えることを
// 確かめる。
func TestPausesCountsOverlapsOnce(t *testing.T) {
	p := Pauses{}.Change(false, atSecond(0)) // 止まっていないときに動き出しても変わらない。
	if p != (Pauses{}) {
		t.Fatalf("got %+v, want the zero value", p)
	}
	p = p.Change(true, atSecond(1)).Change(true, atSecond(3))
	if got := p.totalAt(atSecond(5)); !p.Paused() || got != 4*time.Second {
		t.Errorf("while paused: paused %t for %s, want 4s", p.Paused(), got)
	}
	p = p.Change(false, atSecond(6)).Change(true, atSecond(8)).Change(false, atSecond(9))
	if got := p.totalAt(atSecond(20)); p.Paused() || got != 6*time.Second {
		t.Errorf("after both pauses: paused %t for %s, want 6s", p.Paused(), got)
	}
}

func TestNextStop(t *testing.T) {
	limits := stopLimits{quiet: 10 * time.Second, max: 120 * time.Second, grace: 30 * time.Second}
	never := Pauses{}
	// mark は、p のもとでの s 秒の時点。
	mark := func(p Pauses, s float64) *moment { m := p.moment(atSecond(s)); return &m }
	start := *mark(never, 0)
	for name, tt := range map[string]struct {
		limits   stopLimits
		progress recordingProgress
		pauses   Pauses
		now      float64
		reason   StopReason // 空なら、自動では終えない。
		after    float64
	}{
		"最初のステップの前は上限だけ":          {limits, recordingProgress{started: start}, never, 20, StopMaxDuration, 100},
		"最後のステップから静かな時間":          {limits, recordingProgress{started: start, active: mark(never, 5)}, never, 8, StopQuiet, 7},
		"上限のほうが先":                 {limits, recordingProgress{started: start, active: mark(never, 115)}, never, 116, StopMaxDuration, 4},
		"過ぎていればすぐ":                {limits, recordingProgress{started: start, active: mark(never, 5)}, never, 60, StopQuiet, 0},
		"止まっているあいだは終えない":          {limits, recordingProgress{started: start, active: mark(never, 5)}, pausedDuring([2]float64{6, -1}), 1000, "", 0},
		"続きを実行したら静かな時間を初めから":      {limits, recordingProgress{started: start, active: mark(never, 5)}, pausedDuring([2]float64{6, 60}), 62, StopQuiet, 8},
		"止まっていた時間は上限に数えない":        {limits, recordingProgress{started: start}, pausedDuring([2]float64{10, 310}), 320, StopMaxDuration, 100},
		"記録の前に止まっていた時間は関係ない":      {limits, recordingProgress{started: *mark(pausedDuring([2]float64{-50, 5}), 10)}, pausedDuring([2]float64{-50, 5}), 20, StopMaxDuration, 110},
		"止まったまま始めた記録":             {limits, recordingProgress{started: *mark(pausedDuring([2]float64{-50, -1}), 0)}, pausedDuring([2]float64{-50, 40}), 50, StopMaxDuration, 110},
		"すべて終わったら起動し直しを待つ":        {limits, recordingProgress{started: start, active: mark(never, 5), idle: mark(never, 6)}, never, 20, StopTargetsEnded, 16},
		"起動し直しを待つ時間にも数えない":        {limits, recordingProgress{started: start, active: mark(never, 5), idle: mark(never, 6)}, pausedDuring([2]float64{10, 110}), 116, StopTargetsEnded, 20},
		"一部の起動し直しを待つあいだは静かでも終えない": {limits, recordingProgress{started: start, active: mark(never, 5), restarting: mark(never, 6)}, never, 20, StopQuiet, 16},
		"起動し直しを待つ時間が過ぎたら静かな時間":    {limits, recordingProgress{started: start, active: mark(never, 38), restarting: mark(never, 6)}, never, 40, StopQuiet, 8},
		"自分で終えるまで続ける記録":           {stopLimits{grace: 30 * time.Second}, recordingProgress{started: start, active: mark(never, 5)}, never, 500, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			reason, after, ok := nextStop(tt.limits, tt.progress, tt.pauses, atSecond(tt.now))
			if ok != (tt.reason != "") || reason != tt.reason || after != atSecond(tt.after).Sub(autoStopOrigin) {
				t.Errorf("got %q after %s (%t), want %q after %gs", reason, after, ok, tt.reason, tt.after)
			}
		})
	}
}

// TestRecordingProgressFollow は、起動し直しを待ち始める時点と、アタッチし直したあとの測り直しを確かめる。
func TestRecordingProgressFollow(t *testing.T) {
	never, paused := Pauses{}, pausedDuring([2]float64{1, 4})
	both := sessionCounts{attached: 2, live: 2}
	oneLost := sessionCounts{attached: 2, live: 1, lost: 1}
	r := recordingProgress{started: never.moment(atSecond(0))}.follow(both, never.moment(atSecond(0))).stepped(never.moment(atSecond(1)))
	since := func(m *moment) float64 {
		if m == nil {
			return -1
		}
		return m.at.Sub(autoStopOrigin).Seconds()
	}
	type at struct {
		second float64
		counts sessionCounts
	}
	for name, tt := range map[string]struct {
		pauses                   Pauses
		changes                  []at
		active, idle, restarting float64 // 測り始めた秒。なければ負。
	}{
		"止めていなければ、一部が終わっても待たない": {never, []at{{5, oneLost}, {9, sessionCounts{attached: 3, live: 2}}}, 1, -1, -1},
		"止めたあとなら、初めて終わった時点から待つ": {paused, []at{{5, oneLost}, {9, oneLost}}, 1, -1, 5},
		"アタッチし直したら、静かな時間を測り直す":  {paused, []at{{5, oneLost}, {12, sessionCounts{attached: 3, live: 2}}}, 12, -1, -1},
		"もう1つ終わったら、そこから待つ":      {paused, []at{{5, oneLost}, {20, sessionCounts{attached: 3, live: 1, lost: 2}}}, 20, -1, 20},
		"片方だけアタッチし直しても測り直す": {
			paused, []at{{5, sessionCounts{attached: 2, lost: 2}}, {30, sessionCounts{attached: 3, live: 1, lost: 1}}}, 30, -1, 5,
		},
		"止めていなくても、すべて終わったら待つ": {never, []at{{5, sessionCounts{attached: 2, lost: 2}}}, 1, 5, -1},
	} {
		t.Run(name, func(t *testing.T) {
			got := r
			for _, c := range tt.changes {
				got = got.follow(c.counts, tt.pauses.moment(atSecond(c.second)))
			}
			if since(got.active) != tt.active || since(got.idle) != tt.idle || since(got.restarting) != tt.restarting {
				t.Errorf("got active %g, idle %g, restarting %g, want %g, %g, %g",
					since(got.active), since(got.idle), since(got.restarting), tt.active, tt.idle, tt.restarting)
			}
		})
	}
}
