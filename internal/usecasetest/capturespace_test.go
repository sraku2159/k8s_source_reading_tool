package usecasetest_test

import (
	"context"
	"slices"
	"testing"
	"time"

	tracestorefake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/tracestore/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/port"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// spaceCaptures は、captures を目録として返し、消したものを目録から除く。fail にある ID の Delete は失敗する。
type spaceCaptures struct {
	port.CaptureStore
	captures []domain.Capture
	deleted  []domain.CaptureID
	fail     map[domain.CaptureID]bool
}

func (c *spaceCaptures) List(context.Context) ([]domain.Capture, error) {
	return slices.Clone(c.captures), nil
}

func (c *spaceCaptures) Delete(_ context.Context, id domain.CaptureID) error {
	if c.fail[id] {
		return domain.ErrAgentUnreachable
	}
	i := slices.IndexFunc(c.captures, func(x domain.Capture) bool { return x.ID == id })
	if i < 0 {
		return domain.ErrNotFound
	}
	c.captures = slices.Delete(c.captures, i, i+1)
	c.deleted = append(c.deleted, id)
	return nil
}

type fixedDetailed []domain.DetailedFunction

func (f fixedDetailed) List() []domain.DetailedFunction { return f }

const spaceMiB = int64(1) << 20

var (
	spaceStart = time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	spaceKCM   = domain.ComponentName("kube-controller-manager")
	spaceProc  = domain.Process{Component: spaceKCM, PID: 1}
	spaceFunc  = domain.DetailedFunction{Component: spaceKCM, Function: "syncDeployment"} // 3回
)

func spaceCapture(id domain.CaptureID, minute int) domain.Capture {
	return domain.Capture{ID: id, Component: spaceKCM, Function: spaceFunc.Function, At: spaceStart.Add(time.Duration(minute) * time.Minute), DiskUsage: 30 * spaceMiB}
}

// spaceNow は、消した記録の時刻にする今の時刻。
var spaceNow = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

// spaceTrace は、minute 分に始め、10分後に終えた、captures のマークを持つトレースを作る。
func spaceTrace(t *testing.T, traces port.TraceStore, minute int, captures ...domain.CaptureID) domain.TraceID {
	t.Helper()
	id, err := traces.Create(t.Context(), domain.TraceHeader{StartedAt: spaceStart.Add(time.Duration(minute) * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	var marks []domain.CaptureMark
	for i, c := range captures {
		marks = append(marks, domain.CaptureMark{Capture: c, Component: spaceKCM, Function: spaceFunc.Function, Goroutine: domain.GoroutineID(i + 1)})
	}
	finished := spaceStart.Add(time.Duration(minute+10) * time.Minute)
	if err := traces.Finish(t.Context(), id, domain.TraceResult{Captures: marks, FinishedAt: finished}); err != nil {
		t.Fatal(err)
	}
	return id
}

func newCaptureSpace(t *testing.T, captures port.CaptureStore, traces port.TraceStore, goals *usecase.Goals, budget int64) *usecase.CaptureSpace {
	t.Helper()
	s, err := usecase.NewCaptureSpace(usecase.CaptureSpaceConfig{
		Captures: captures, Traces: traces, Goals: goals, Detailed: fixedDetailed{spaceFunc}, Budget: budget,
		Now: func() time.Time { return spaceNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Evict は、ゴールに結んだトレースのスナップショットと、記録の途中のトレースの始まりより後のスナップショットを消さず、
// ほかを古いものから、空きが U（30MiB × 3 = 90MiB）に届くまで消す。消せなかったものは Failed に入れ、次に古いものを
// 消して続ける。消したものは、そのマークを持つトレースに、上限のため消した記録を足す。
func TestEvictCaptures(t *testing.T) {
	ctx := t.Context()
	traces := tracestorefake.New()
	goals := newPlainGoals(t)
	oldTrace := spaceTrace(t, traces, 0, "old")
	linked := spaceTrace(t, traces, 1, "linked")
	many := spaceTrace(t, traces, 2, "a", "b", "fails", "c")
	g := createGoal(t, goals, "Pod ができるまで")
	if err := goals.AddTrace(ctx, g, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := traces.Create(ctx, domain.TraceHeader{StartedAt: spaceStart.Add(10 * time.Minute)}); err != nil { // 記録の途中
		t.Fatal(err)
	}
	captures := &spaceCaptures{
		captures: []domain.Capture{
			spaceCapture("old", 0), spaceCapture("linked", 1), spaceCapture("a", 2), spaceCapture("b", 3),
			spaceCapture("fails", 4), spaceCapture("c", 5), spaceCapture("recording", 11),
		},
		fail: map[domain.CaptureID]bool{"fails": true},
	}
	// 使っている 210MiB。上限 210MiB なら空き 0 で、90MiB（3つ）を消す。
	s := newCaptureSpace(t, captures, traces, goals, 210*spaceMiB)

	est, err := s.Estimate(ctx, usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.CaptureID{"old", "a", "b"}; !est.Short() || !slices.Equal(capIDs(est.Evict()), want) {
		t.Errorf("Estimate: Short = %v, Evict = %v, want true and %v", est.Short(), capIDs(est.Evict()), want)
	}
	if len(captures.deleted) != 0 {
		t.Fatalf("Estimate deleted %v, want nothing", captures.deleted)
	}

	// 上限 180MiB なら空き −30MiB で、120MiB（4つ）を消す。"fails" は消せないので、次の "c" を消す。
	s = newCaptureSpace(t, captures, traces, goals, 180*spaceMiB)
	res, err := s.Evict(ctx, usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.CaptureID{"old", "a", "b", "c"}; !slices.Equal(captures.deleted, want) || !slices.Equal(capIDs(res.Deleted), want) {
		t.Errorf("deleted = %v (result %v), want %v", captures.deleted, capIDs(res.Deleted), want)
	}
	if len(res.Failed) != 1 || res.Failed["fails"] == nil {
		t.Errorf("Failed = %v, want only fails", res.Failed)
	}
	for _, id := range []domain.CaptureID{"linked", "recording", "fails"} {
		if !slices.ContainsFunc(captures.captures, func(c domain.Capture) bool { return c.ID == id }) {
			t.Errorf("capture %s was deleted, want kept", id)
		}
	}
	if res.Unrecorded != nil {
		t.Errorf("Unrecorded = %v, want none", res.Unrecorded)
	}
	// 消した記録は、マークを持つトレースにだけ足す（"old" の時刻 0 分は many の始まりより前、"a" 〜 "c" は oldTrace の
	// 時刻の範囲にも入るが、oldTrace のマークにはない）。消せなかった "fails" の記録は足さない。
	for id, want := range map[domain.TraceID][]domain.CaptureID{oldTrace: {"old"}, linked: nil, many: {"a", "b", "c"}} {
		tr, err := traces.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var got []domain.CaptureID
		for _, d := range tr.CaptureDeletions {
			if d.Reason != domain.CaptureDeletedForSpace || !d.At.Equal(spaceNow) {
				t.Errorf("trace %s: deletion %+v, want reason %q at %v", id, d, domain.CaptureDeletedForSpace, spaceNow)
			}
			got = append(got, d.Capture)
		}
		if !slices.Equal(got, want) {
			t.Errorf("trace %s: deleted captures = %v, want %v", id, got, want)
		}
	}
}

// 見積もりのあとでゴールに結んだトレースのスナップショットは、消す直前に読み直して消さない。
func TestEvictCapturesRechecksGoals(t *testing.T) {
	ctx := t.Context()
	traces := tracestorefake.New()
	goals := newPlainGoals(t)
	first := spaceTrace(t, traces, 0, "x")
	spaceTrace(t, traces, 1, "y")
	g := createGoal(t, goals, "Pod ができるまで")
	captures := &spaceCaptures{captures: []domain.Capture{spaceCapture("x", 0), spaceCapture("y", 1)}}
	// 見積もりのあと、x を消す前の読み直しの前に、x のトレースをゴールに結ぶ。
	s := newCaptureSpace(t, &linkingCaptures{spaceCaptures: captures, link: func() {
		if err := goals.AddTrace(ctx, g, first); err != nil {
			t.Error(err)
		}
	}}, traces, goals, 30*spaceMiB) // 使っている 60MiB、空き −30MiB → 2つとも消す
	res, err := s.Evict(ctx, usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.CaptureID{"y"}; !slices.Equal(captures.deleted, want) || !slices.Equal(capIDs(res.Deleted), want) {
		t.Errorf("deleted = %v (result %v), want %v", captures.deleted, capIDs(res.Deleted), want)
	}
}

// linkingCaptures は、2回目の List（Evict が見積もりを作ったあと、最初に消す前の読み直し）で link を呼ぶ。
type linkingCaptures struct {
	*spaceCaptures
	lists int
	link  func()
}

func (c *linkingCaptures) List(ctx context.Context) ([]domain.Capture, error) {
	c.lists++
	if c.lists == 2 {
		c.link()
	}
	return c.spaceCaptures.List(ctx)
}

func capIDs(cs []domain.Capture) []domain.CaptureID {
	var out []domain.CaptureID
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

// failingDeletions は、AppendCaptureDeletion が失敗するトレースの保存先。
type failingDeletions struct{ port.TraceStore }

func (failingDeletions) AppendCaptureDeletion(context.Context, domain.TraceID, domain.CaptureDeletion) error {
	return domain.ErrAgentUnreachable
}

// 消した記録を足せなくても、消したことは変わらず、Unrecorded に入れる。
func TestEvictCapturesReportsUnrecorded(t *testing.T) {
	ctx := t.Context()
	traces := tracestorefake.New()
	spaceTrace(t, traces, 0, "x")
	captures := &spaceCaptures{captures: []domain.Capture{spaceCapture("x", 0)}}
	s := newCaptureSpace(t, captures, failingDeletions{traces}, newPlainGoals(t), 30*spaceMiB) // 空き 0 → x を消す
	res, err := s.Evict(ctx, usecase.CaptureSpaceRequest{Processes: []domain.Process{spaceProc}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []domain.CaptureID{"x"}; !slices.Equal(capIDs(res.Deleted), want) {
		t.Errorf("Deleted = %v, want %v", capIDs(res.Deleted), want)
	}
	if len(res.Unrecorded) != 1 || res.Unrecorded["x"] == nil {
		t.Errorf("Unrecorded = %v, want only x", res.Unrecorded)
	}
}
