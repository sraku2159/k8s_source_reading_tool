package httpapi_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect"

	"github.com/sraku2159/k8s_source_reading_tool/internal/adapter/httpapi"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// stubCaptureSpace は httpapi.CaptureSpace の試験用の実装。決めた見積もりを返し、Evict を呼んだときの記録の状態を覚える。
type stubCaptureSpace struct {
	estimate usecase.CaptureSpaceEstimate
	rec      *stubRecording

	mu     sync.Mutex
	goals  []domain.GoalID
	evicts []bool // Evict を呼んだとき、記録の途中だったか。
}

func (s *stubCaptureSpace) Estimate(_ context.Context, goal domain.GoalID) (usecase.CaptureSpaceEstimate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goals = append(s.goals, goal)
	return s.estimate, nil
}

func (s *stubCaptureSpace) Evict(_ context.Context, goal domain.GoalID) (usecase.EvictResult, error) {
	_, recording := s.rec.Current()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.goals = append(s.goals, goal)
	s.evicts = append(s.evicts, recording)
	return usecase.EvictResult{Estimate: s.estimate, Deleted: s.estimate.Evict()}, nil
}

func (s *stubCaptureSpace) evicted() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.evicts)
}

const spaceMiB = int64(1) << 20

// shortEstimate は、kube-controller-manager の空きが足りず、old を消す見積もり。
func shortEstimate() usecase.CaptureSpaceEstimate {
	return usecase.CaptureSpaceEstimate{
		Components: []usecase.CaptureComponentEstimate{{
			Component: "kube-controller-manager", Budget: 100 * spaceMiB, Used: 90 * spaceMiB, Free: 10 * spaceMiB,
			Upper: 30 * spaceMiB, Expected: 20 * spaceMiB, HasExpected: true,
			Evict: []domain.Capture{{ID: "old", Component: "kube-controller-manager", DiskUsage: 30 * spaceMiB}},
		}},
		Functions: []usecase.CaptureFunctionEstimate{{
			Component: "kube-controller-manager", Function: syncDeployment,
			SizeMax: 10 * spaceMiB, SizeMean: 8 * spaceMiB, SizeSamples: 4, SizeSource: usecase.CaptureSizeFromComponent,
			Limit: 3, Processes: 1, Upper: 30 * spaceMiB, Samples: 2, SameGoal: true, ExpectedHits: 2.5, Expected: 20 * spaceMiB,
		}},
	}
}

func withCaptureSpace(space httpapi.CaptureSpace) func(*httpapi.Config) {
	return func(c *httpapi.Config) {
		c.Snapshots.Captures = &countingStore{} // 目録を組み立てた起動にするだけ（この試験では呼ばない）
		c.Snapshots.CaptureSpace = space
	}
}

// 見積もりは、関数ごとの行とコンポーネントごとの合計を、空きが足りないこと、消すスナップショットと一緒に返す。
// 目録を組み立てていなければ空を返す。
func TestEstimateCaptureSpace(t *testing.T) {
	space := &stubCaptureSpace{estimate: shortEstimate(), rec: &stubRecording{}}
	client := newFixtureWith(t, nil, withCaptureSpace(space)).captureClient()

	res, err := client.EstimateCaptureSpace(t.Context(), connect.NewRequest(&uiv1.EstimateCaptureSpaceRequest{GoalId: "goal-1"}))
	if err != nil {
		t.Fatal(err)
	}
	cs := res.Msg.GetComponents()
	if len(cs) != 1 || !cs[0].GetShort() || cs[0].GetFree() != 10*spaceMiB || cs[0].GetUpper() != 30*spaceMiB || !cs[0].GetHasExpected() ||
		len(cs[0].GetEvict()) != 1 || cs[0].GetEvict()[0].GetId() != "old" {
		t.Errorf("components = %v, want kube-controller-manager short with old to delete", cs)
	}
	fs := res.Msg.GetFunctions()
	if len(fs) != 1 || fs[0].GetSizeMax() != 10*spaceMiB || fs[0].GetSizeMean() != 8*spaceMiB || fs[0].GetSizeSamples() != 4 ||
		fs[0].GetSizeSource() != uiv1.CaptureSizeSource_CAPTURE_SIZE_SOURCE_COMPONENT || fs[0].GetLimit() != 3 || !fs[0].GetHasExpected() ||
		fs[0].GetExpectedHits() != 2.5 || !fs[0].GetSameGoal() {
		t.Errorf("functions = %v, want every field of syncDeployment", fs)
	}
	if !slices.Equal(space.goals, []domain.GoalID{"goal-1"}) {
		t.Errorf("goals = %v, want goal-1", space.goals)
	}

	bare := newFixtureWith(t, nil).captureClient()
	empty, err := bare.EstimateCaptureSpace(t.Context(), connect.NewRequest(&uiv1.EstimateCaptureSpaceRequest{}))
	if err != nil || len(empty.Msg.GetComponents()) != 0 || len(empty.Msg.GetFunctions()) != 0 {
		t.Errorf("EstimateCaptureSpace without captures = %v, %v, want empty", empty, err)
	}
}

// evict_captures を添えて送信すると、記録を始める直前に消し、消したスナップショットの ID を返す。添えないとき、
// 記録の途中のとき、記録せずに送るときは消さない。
func TestSubmitEvictsCaptures(t *testing.T) {
	manifest := "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: web\n  namespace: default\n"
	cases := []struct {
		name      string
		evict     bool
		recording bool
		without   bool
		want      []string
	}{
		{name: "evict", evict: true, want: []string{"old"}},
		{name: "no evict"},
		{name: "while recording", evict: true, recording: true},
		{name: "without recording", evict: true, without: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := &stubRecording{}
			space := &stubCaptureSpace{estimate: shortEstimate(), rec: rec}
			f := newFixtureWith(t, nil, func(cfg *httpapi.Config) {
				withRecording(rec)(cfg)
				withCaptureSpace(space)(cfg)
			})
			f.addKinds()
			if c.recording {
				if _, err := f.traceClient().StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{})); err != nil {
					t.Fatal(err)
				}
			}
			res, err := f.objectClient().SubmitObject(t.Context(), connect.NewRequest(&uiv1.SubmitObjectRequest{
				Operation: "create", Manifest: manifest, EvictCaptures: c.evict, WithoutRecording: c.without,
			}))
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Msg.GetEvictedCaptures(); !slices.Equal(got, c.want) {
				t.Errorf("evicted = %v, want %v", got, c.want)
			}
			wantCalls := 0
			if c.want != nil {
				wantCalls = 1
			}
			if got := space.evicted(); len(got) != wantCalls || slices.Contains(got, true) {
				t.Errorf("Evict calls (recording at the call) = %v, want %d before recording starts", got, wantCalls)
			}
		})
	}
}

// evict_captures を添えて記録を始めると、始める直前に消し、消したスナップショットの ID を返す。
func TestStartRecordingEvictsCaptures(t *testing.T) {
	rec := &stubRecording{}
	space := &stubCaptureSpace{estimate: shortEstimate(), rec: rec}
	f := newFixtureWith(t, nil, func(cfg *httpapi.Config) {
		withRecording(rec)(cfg)
		withCaptureSpace(space)(cfg)
	})
	res, err := f.traceClient().StartRecording(t.Context(), connect.NewRequest(&uiv1.StartRecordingRequest{EvictCaptures: true}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.GetEvictedCaptures(); !slices.Equal(got, []string{"old"}) {
		t.Errorf("evicted = %v, want [old]", got)
	}
	if got := space.evicted(); !slices.Equal(got, []bool{false}) {
		t.Errorf("Evict calls = %v, want one before recording starts", got)
	}
}
