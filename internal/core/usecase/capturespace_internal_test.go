package usecase

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

const mib = int64(1) << 20

func storedCapture(id domain.CaptureID, component domain.ComponentName, minute int, size int64) domain.Capture {
	return domain.Capture{
		ID: id, Component: component, At: time.Date(2026, 12, 21, 0, minute, 0, 0, time.UTC), DiskUsage: size,
	}
}

func captureIDs(cs []domain.Capture) []domain.CaptureID {
	var out []domain.CaptureID
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

var (
	kcm       = domain.ComponentName("kube-controller-manager")
	scheduler = domain.ComponentName("kube-scheduler")
	syncDep   = domain.DetailedFunction{Component: kcm, Function: "syncDeployment"}           // 回数はデフォルト（3）
	syncRS    = domain.DetailedFunction{Component: kcm, Function: "syncReplicaSet", Limit: 5} // 回数 5
	schedOne  = domain.DetailedFunction{Component: scheduler, Function: "scheduleOne", Limit: 1}
)

// U は M̂(c) × N_f × P(c) の和、E は M̄(c) × E[K_f] の和。M̂(c) と M̄(c) は c で取ったスナップショットの DiskUsage の
// 最大と平均で、c のものがなければほかのコンポーネントのもので代える。E[K_f] は、ゴールに結んだ記録に f があれば
// それだけで数え、なければ過去の記録全体で数える。当たった回数は N_f × P(c) で頭打ちにする。過去の記録のない関数は
// E を出さない。
func TestEstimateCaptureSpace(t *testing.T) {
	in := CaptureSpaceInput{
		Functions: []domain.DetailedFunction{syncRS, syncDep, schedOne, {Component: "etcd", Function: "Put"}},
		Processes: map[domain.ComponentName]int{kcm: 1, scheduler: 2, "kube-apiserver": 1},
		Stored: []domain.Capture{
			storedCapture("k1", kcm, 0, 40*mib),
			storedCapture("k2", kcm, 1, 20*mib), // kcm: 最大 40、平均 30
		},
		GoalHistory: []CaptureHits{{syncDep.Key(): 2}, {syncDep.Key(): 3}},
		History: []CaptureHits{
			{syncDep.Key(): 9, syncRS.Key(): 9}, // syncRS は 5 で頭打ち
			{syncRS.Key(): 2},
		},
		Budget: 1 << 30,
	}
	got := EstimateCaptureSpace(in)

	kcmSize := CaptureFunctionEstimate{SizeMax: 40 * mib, SizeMean: 30 * mib, SizeSamples: 2, SizeSource: CaptureSizeFromComponent}
	want := []CaptureFunctionEstimate{
		withSize(CaptureFunctionEstimate{
			Component: kcm, Function: "syncDeployment", Limit: 3, Processes: 1, Upper: 120 * mib,
			Samples: 2, SameGoal: true, ExpectedHits: 2.5, Expected: 75 * mib,
		}, kcmSize),
		withSize(CaptureFunctionEstimate{
			Component: kcm, Function: "syncReplicaSet", Limit: 5, Processes: 1, Upper: 200 * mib,
			Samples: 2, ExpectedHits: 3.5, Expected: 105 * mib,
		}, kcmSize),
		// scheduler のスナップショットはないので、ほかのコンポーネント（kcm）のもので代える。
		withSize(CaptureFunctionEstimate{
			Component: scheduler, Function: "scheduleOne", Limit: 1, Processes: 2, Upper: 80 * mib,
		}, CaptureFunctionEstimate{SizeMax: 40 * mib, SizeMean: 30 * mib, SizeSamples: 2, SizeSource: CaptureSizeFromOthers}),
	}
	if !slices.Equal(got.Functions, want) {
		t.Errorf("Functions =\n%+v\nwant\n%+v", got.Functions, want)
	}
	if n := len(got.Components); n != 2 {
		t.Fatalf("got %d components, want 2 (etcd has no process)", n)
	}
	k := got.Components[0]
	if k.Component != kcm || k.Used != 60*mib || k.Free != (1<<30)-60*mib || k.Upper != 320*mib || k.Expected != 180*mib || !k.HasExpected {
		t.Errorf("kcm = %+v, want used 60MiB, upper 320MiB, expected 180MiB", k)
	}
	s := got.Components[1]
	if s.Upper != 80*mib || s.HasExpected {
		t.Errorf("scheduler = %+v, want upper 80MiB and no expected (no history)", s)
	}
	if got.Short() || len(got.Evict()) != 0 {
		t.Errorf("Short = %v, Evict = %v, want enough space", got.Short(), got.Evict())
	}
}

func withSize(e, size CaptureFunctionEstimate) CaptureFunctionEstimate {
	e.SizeMax, e.SizeMean, e.SizeSamples, e.SizeSource = size.SizeMax, size.SizeMean, size.SizeSamples, size.SizeSource
	return e
}

// 大きさは、同じコンポーネントの新しいもの CaptureSizeWindow 個だけで出す。DiskUsage が分からない（0）ものは数えない。
func TestCaptureSizesWindow(t *testing.T) {
	var stored []domain.Capture
	stored = append(stored, storedCapture("old-big", kcm, 0, 500*mib)) // 窓の外
	for i := range CaptureSizeWindow {
		stored = append(stored, storedCapture(domain.CaptureID(fmt.Sprint("c", i)), kcm, i+1, int64(10+i)*mib))
	}
	stored = append(stored, storedCapture("unknown", kcm, 59, 0))
	got := captureSizes(stored)(kcm)
	if got.max != 29*mib || got.samples != CaptureSizeWindow || got.source != CaptureSizeFromComponent {
		t.Errorf("size = %+v, want max 29MiB from %d captures of the component", got, CaptureSizeWindow)
	}
	if mean := int64(195) * mib / 10; got.mean != mean { // 10〜29 の平均 19.5
		t.Errorf("mean = %d, want %d", got.mean, mean)
	}
}

// 空きが U に足りないコンポーネントでは、消さないものを除いて At の古いものから、空きが U に届くまで選ぶ。ほかの
// コンポーネントのものは選ばない。全部選んでも足りなければ、足りない分を出す。
func TestEstimateCaptureSpaceEviction(t *testing.T) {
	stored := []domain.Capture{
		storedCapture("linked", kcm, 0, 30*mib),
		storedCapture("a", kcm, 1, 30*mib),
		storedCapture("other", scheduler, 2, 30*mib),
		storedCapture("b", kcm, 3, 30*mib),
		storedCapture("c", kcm, 4, 30*mib),
		storedCapture("recording", kcm, 5, 30*mib),
	}
	tests := []struct {
		name      string
		budget    int64
		wantEvict []domain.CaptureID
		wantShort int64
	}{
		// 使っている 150MiB、U は 90MiB（30MiB × 3）。
		{name: "enough", budget: 240 * mib},
		{name: "one", budget: 220 * mib, wantEvict: []domain.CaptureID{"a"}},      // 空き 70、足りない 20
		{name: "two", budget: 190 * mib, wantEvict: []domain.CaptureID{"a", "b"}}, // 空き 40、足りない 50
		{name: "not enough", budget: 100 * mib, wantEvict: []domain.CaptureID{"a", "b", "c"}, wantShort: 50 * mib},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EstimateCaptureSpace(CaptureSpaceInput{
				Functions: []domain.DetailedFunction{syncDep},
				Processes: map[domain.ComponentName]int{kcm: 1},
				Stored:    stored,
				Protected: map[domain.CaptureID]bool{"linked": true, "recording": true},
				Budget:    tt.budget,
			})
			if ids := captureIDs(got.Evict()); !slices.Equal(ids, tt.wantEvict) {
				t.Errorf("Evict = %v, want %v", ids, tt.wantEvict)
			}
			if got.Short() != (tt.wantEvict != nil) {
				t.Errorf("Short = %v, want %v", got.Short(), tt.wantEvict != nil)
			}
			if s := got.Components[0].Shortfall; s != tt.wantShort {
				t.Errorf("Shortfall = %d, want %d", s, tt.wantShort)
			}
		})
	}
}

// スナップショットが1つも残っていなければ大きさが分からないので、U に入れず、そのことを出す。
func TestEstimateCaptureSpaceUnknownSize(t *testing.T) {
	got := EstimateCaptureSpace(CaptureSpaceInput{
		Functions: []domain.DetailedFunction{syncDep},
		Processes: map[domain.ComponentName]int{kcm: 1},
		History:   []CaptureHits{{syncDep.Key(): 1}},
		Budget:    1 << 30,
	})
	c := got.Components[0]
	if !c.UnknownSize || c.Upper != 0 || c.HasExpected || got.Functions[0].HasExpected() {
		t.Errorf("component = %+v, function = %+v, want unknown size and no expected", c, got.Functions[0])
	}
}

// 当たった回数は、取ったマークと、入口に当たったが取らなかったマークの和。取り付けられなかった（goroutine のない）
// マークは数えない。
func TestTraceHits(t *testing.T) {
	tr := domain.Trace{Result: &domain.TraceResult{
		Captures: []domain.CaptureMark{
			{Component: kcm, Function: "syncDeployment", Goroutine: 1},
			{Component: kcm, Function: "syncDeployment", Goroutine: 2},
		},
		CaptureSkips: []domain.CaptureSkipMark{
			{Component: kcm, Function: "syncDeployment", Goroutine: 3, Reason: domain.CaptureOverBudget},
			{Component: scheduler, Function: "scheduleOne", Reason: domain.CaptureFailed},
		},
	}}
	got := traceHits(tr)
	if len(got) != 1 || got[syncDep.Key()] != 3 {
		t.Errorf("traceHits = %v, want only syncDeployment: 3", got)
	}
	if h := traceHits(domain.Trace{}); len(h) != 0 {
		t.Errorf("traceHits of recording trace = %v, want empty", h)
	}
}

// コンポーネントの E は、E を出せた関数だけの和にする。過去の記録がない関数が1つあっても、ほかの関数の E は出す。
// 除いた関数は、関数ごとの見積もりで分かる。
func TestEstimateCaptureSpaceExpectedSkipsFunctionsWithoutHistory(t *testing.T) {
	got := EstimateCaptureSpace(CaptureSpaceInput{
		Functions: []domain.DetailedFunction{syncDep, syncRS},
		Processes: map[domain.ComponentName]int{kcm: 1},
		Stored:    []domain.Capture{storedCapture("k1", kcm, 0, 10*mib)},
		History:   []CaptureHits{{syncDep.Key(): 2}}, // syncRS の記録はない
		Budget:    1 << 30,
	})
	c := got.Components[0]
	if !c.HasExpected || c.Expected != 20*mib || c.Upper != 80*mib {
		t.Errorf("component = %+v, want expected 20MiB (syncDeployment only) and upper 80MiB", c)
	}
	if !got.Functions[0].HasExpected() || got.Functions[1].HasExpected() {
		t.Errorf("functions = %+v, want only syncDeployment to have expected", got.Functions)
	}
}

// 残したバイナリの分の空きは、同じビルドの最後のスナップショットを消したときに戻る。1つ消しただけで戻ると数えると、
// 消す数が足りず、新しい記録で取れなくなる（#976）。
func TestEstimateCaptureSpaceEvictionWithSharedBinaries(t *testing.T) {
	built := func(id domain.CaptureID, minute int, binary string) domain.Capture {
		c := storedCapture(id, kcm, minute, 10*mib)
		c.Binary, c.BinaryDiskUsage = binary, 100*mib
		return c
	}
	stored := []domain.Capture{built("old1", 1, "1:1"), built("old2", 2, "1:1"), built("new1", 3, "1:2"), built("new2", 4, "1:2")}
	// 使っているのは 10×4 + 100×2 = 240 MiB。次の記録の上限 U は 10×3 = 30 MiB。
	for _, tc := range []struct {
		name      string
		budget    int64
		protected map[domain.CaptureID]bool
		evict     []domain.CaptureID
		shortfall int64
	}{
		{"足りている", 270 * mib, nil, nil, 0},
		{"1つで足りる", 260 * mib, nil, []domain.CaptureID{"old1"}, 0},
		{"同じビルドの最後の1つまで", 250 * mib, nil, []domain.CaptureID{"old1", "old2"}, 0},
		{"ゴールに結んだものがバイナリを使う", 210 * mib, map[domain.CaptureID]bool{"old2": true}, []domain.CaptureID{"old1", "new1", "new2"}, 0},
		{"全部消しても足りない", 20 * mib, nil, []domain.CaptureID{"old1", "old2", "new1", "new2"}, 10 * mib},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := EstimateCaptureSpace(CaptureSpaceInput{
				Functions: []domain.DetailedFunction{syncDep}, Processes: map[domain.ComponentName]int{kcm: 1},
				Stored: stored, Protected: tc.protected, Budget: tc.budget,
			}).Components[0]
			if got.Used != 240*mib || got.Upper != 30*mib {
				t.Fatalf("used %d and upper %d, want 240 and 30 MiB", got.Used/mib, got.Upper/mib)
			}
			if ids := captureIDs(got.Evict); !slices.Equal(ids, tc.evict) || got.Shortfall != tc.shortfall {
				t.Errorf("evict %v with shortfall %d MiB, want %v and %d MiB", ids, got.Shortfall/mib, tc.evict, tc.shortfall/mib)
			}
		})
	}
}
