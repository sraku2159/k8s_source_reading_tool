package usecase

import (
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

// U は M(c) × N_f × P(c) の和、E は M(c) × E[K_f] の和。M(c) は読めたメモリの大きさを先に使い、なければ直前の
// スナップショットの DiskUsage。E[K_f] は、ゴールに結んだ記録に f があればそれだけで数え、なければ過去の記録全体で数える。
// 当たった回数は N_f × P(c) で頭打ちにする。過去の記録のない関数は E を出さず、M(c) が分からない関数は U に入れない。
func TestEstimateCaptureSpace(t *testing.T) {
	in := CaptureSpaceInput{
		Functions: []domain.DetailedFunction{syncRS, syncDep, schedOne, {Component: "etcd", Function: "Put"}},
		Processes: map[domain.ComponentName]int{kcm: 1, scheduler: 2, "kube-apiserver": 1},
		Memory:    map[domain.ComponentName]int64{scheduler: 200 * mib},
		Stored: []domain.Capture{
			storedCapture("old", kcm, 0, 40*mib),
			storedCapture("new", kcm, 1, 30*mib), // 直前のスナップショット
			storedCapture("s1", scheduler, 2, 20*mib),
		},
		GoalHistory: []CaptureHits{{syncDep.Key(): 2}, {syncDep.Key(): 3}},
		History: []CaptureHits{
			{syncDep.Key(): 9, syncRS.Key(): 9}, // syncRS は 5 で頭打ち
			{syncRS.Key(): 2},
		},
		Budget: 1 << 30,
	}
	got := EstimateCaptureSpace(in)

	want := []CaptureFunctionEstimate{
		{
			Component: kcm, Function: "syncDeployment", Size: 30 * mib, SizeSource: CaptureSizeFromLastCapture,
			Limit: 3, Processes: 1, Upper: 90 * mib, Samples: 2, SameGoal: true, ExpectedHits: 2.5, Expected: 75 * mib,
		},
		{
			Component: kcm, Function: "syncReplicaSet", Size: 30 * mib, SizeSource: CaptureSizeFromLastCapture,
			Limit: 5, Processes: 1, Upper: 150 * mib, Samples: 2, ExpectedHits: 3.5, Expected: 105 * mib,
		},
		{
			Component: scheduler, Function: "scheduleOne", Size: 200 * mib, SizeSource: CaptureSizeFromMemory,
			Limit: 1, Processes: 2, Upper: 400 * mib,
		},
	}
	if !slices.Equal(got.Functions, want) {
		t.Errorf("Functions =\n%+v\nwant\n%+v", got.Functions, want)
	}
	if n := len(got.Components); n != 2 {
		t.Fatalf("got %d components, want 2 (etcd has no process)", n)
	}
	k := got.Components[0]
	if k.Component != kcm || k.Used != 70*mib || k.Free != (1<<30)-70*mib || k.Upper != 240*mib || k.Expected != 180*mib || !k.HasExpected {
		t.Errorf("kcm = %+v, want used 70MiB, upper 240MiB, expected 180MiB", k)
	}
	s := got.Components[1]
	if s.Upper != 400*mib || s.HasExpected {
		t.Errorf("scheduler = %+v, want upper 400MiB and no expected (no history)", s)
	}
	if got.Short() || len(got.Evict()) != 0 {
		t.Errorf("Short = %v, Evict = %v, want enough space", got.Short(), got.Evict())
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

// M(c) が分からない（メモリも読めず、スナップショットもない）関数は U に入れず、そのことを出す。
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
