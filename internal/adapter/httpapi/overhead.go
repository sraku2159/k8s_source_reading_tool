package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"sigs.k8s.io/yaml"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
	uiv1 "github.com/sraku2159/k8s_source_reading_tool/internal/gen/ui/v1"
)

// OverheadMeter は追跡の重さを測る（usecase.OverheadMeter が満たす）。測り終えるまで戻らない。
type OverheadMeter interface {
	Measure(ctx context.Context, req usecase.OverheadRequest) (domain.Trace, error)
}

var errNoOverheadMeter = fmt.Errorf("overhead measurement is not configured: %w", domain.ErrNotReady)

// overheadJob は、最後に始めた重さの測定の状態。MeasureOverhead が裏で始め、GetOverheadMeasurement が読む。
type overheadJob struct {
	meter OverheadMeter
	// ctx は測定の寿命（Config.Context）。リクエストが終わっても測り続ける。
	ctx     context.Context
	pending *sync.WaitGroup
	now     func() time.Time

	mu    sync.Mutex
	state overheadState
}

// overheadState は、1回の測定の状態。値で受け渡す。
type overheadState struct {
	phase    uiv1.OverheadMeasurementState
	name     string
	runs     int
	traceID  domain.TraceID
	err      string
	started  time.Time
	finished time.Time
}

func newOverheadJob(meter OverheadMeter, ctx context.Context, pending *sync.WaitGroup) *overheadJob {
	return &overheadJob{
		meter: meter, ctx: ctx, pending: pending, now: time.Now,
		state: overheadState{phase: uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_IDLE},
	}
}

// start は、測っている途中でなければ測定を裏で始める。
func (j *overheadJob) start(req usecase.OverheadRequest, runs int) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state.phase == uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_RUNNING {
		return fmt.Errorf("overhead of %q is being measured: %w", j.state.name, domain.ErrAlreadyExists)
	}
	j.state = overheadState{
		phase: uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_RUNNING,
		name:  req.Name, runs: runs, started: j.now(),
	}
	j.pending.Add(1)
	go func() {
		defer j.pending.Done()
		trace, err := j.meter.Measure(j.ctx, req)
		j.finish(trace.ID, err)
	}()
	return nil
}

func (j *overheadJob) finish(id domain.TraceID, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.state = finishedOverhead(j.state, id, err, j.now())
}

func (j *overheadJob) current() overheadState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state
}

// finishedOverhead は、途中の状態 s に、測り終えた結果を入れた状態を返す。
func finishedOverhead(s overheadState, id domain.TraceID, err error, at time.Time) overheadState {
	s.traceID, s.finished = id, at
	s.phase = uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_SUCCEEDED
	if err != nil {
		s.phase, s.err = uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_FAILED, err.Error()
	}
	return s
}

// MeasureOverhead は uiv1connect.TraceServiceHandler を満たす。マニフェストと回数を確かめてから、測定を裏で始めて
// すぐに戻る。
func (t traceService) MeasureOverhead(ctx context.Context, req *connect.Request[uiv1.MeasureOverheadRequest]) (*connect.Response[uiv1.MeasureOverheadResponse], error) {
	if t.overhead == nil {
		return nil, toConnectError(errNoOverheadMeter)
	}
	runs := int(req.Msg.GetRuns())
	if runs == 0 {
		runs = usecase.DefaultOverheadRuns
	}
	if runs < 1 || runs > usecase.MaxOverheadRuns {
		return nil, toConnectError(fmt.Errorf("runs %d is out of 1..%d: %w", req.Msg.GetRuns(), usecase.MaxOverheadRuns, domain.ErrInvalidArgument))
	}
	manifest := []byte(req.Msg.GetManifest())
	obj, err := objectFromManifest(manifest)
	if err != nil {
		return nil, toConnectError(err)
	}
	if t.recording != nil {
		if id, ok := t.recording.Current(); ok {
			return nil, toConnectError(fmt.Errorf("trace %s is being recorded: %w", id, domain.ErrAlreadyExists))
		}
	}
	// 名前を替えても置かれる namespace は同じなので、一度だけ決める（SubmitObject と同じ決め方）。
	if obj, err = withNamespace(ctx, t.namespaces, obj); err != nil {
		return nil, toConnectError(err)
	}
	err = t.overhead.start(usecase.OverheadRequest{Name: obj.Name, Object: renamedObject(manifest, obj.Namespace), Runs: runs}, runs)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&uiv1.MeasureOverheadResponse{Runs: int32(runs)}), nil
}

// GetOverheadMeasurement は uiv1connect.TraceServiceHandler を満たす。測る準備がなければ、一度も測っていないと答える。
func (t traceService) GetOverheadMeasurement(context.Context, *connect.Request[uiv1.GetOverheadMeasurementRequest]) (*connect.Response[uiv1.GetOverheadMeasurementResponse], error) {
	if t.overhead == nil {
		return connect.NewResponse(&uiv1.GetOverheadMeasurementResponse{State: uiv1.OverheadMeasurementState_OVERHEAD_MEASUREMENT_STATE_IDLE}), nil
	}
	return connect.NewResponse(overheadStateToProto(t.overhead.current())), nil
}

func overheadStateToProto(s overheadState) *uiv1.GetOverheadMeasurementResponse {
	out := &uiv1.GetOverheadMeasurementResponse{
		State: s.phase, Name: s.name, Runs: int32(s.runs), TraceId: string(s.traceID), Error: s.err,
	}
	if !s.started.IsZero() {
		out.StartedAt = timestamppb.New(s.started)
	}
	if !s.finished.IsZero() {
		out.FinishedAt = timestamppb.New(s.finished)
	}
	return out
}

// renamedObject は、manifest の metadata.name を受け取った名前に替え、namespace に置くオブジェクトを返す関数を返す。
// manifest は objectFromManifest で読めることを確かめたもの。
func renamedObject(manifest []byte, namespace string) func(name string) (domain.Object, error) {
	return func(name string) (domain.Object, error) {
		renamed, err := renameManifest(manifest, name)
		if err != nil {
			return domain.Object{}, err
		}
		obj, err := objectFromManifest(renamed)
		if err != nil {
			return domain.Object{}, err
		}
		obj.Namespace = namespace
		return obj, nil
	}
}

// renameManifest は、YAML か JSON のマニフェストの metadata.name を name に替えた JSON を返す。
func renameManifest(manifest []byte, name string) ([]byte, error) {
	raw, err := yaml.YAMLToJSON(manifest)
	if err != nil {
		return nil, fmt.Errorf("manifest: %w: %w", domain.ErrInvalidArgument, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("manifest: %w: %w", domain.ErrInvalidArgument, err)
	}
	meta, ok := doc["metadata"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("manifest: metadata is not an object: %w", domain.ErrInvalidArgument)
	}
	meta["name"] = name
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, errors.Join(domain.ErrInvalidArgument, err)
	}
	return out, nil
}

// overheadSummaryToProto は、組ごとの値があるときの差のまとめを返す。なければ nil。
func overheadSummaryToProto(o *domain.Overhead) *uiv1.OverheadSummary {
	if o == nil {
		return nil
	}
	s, ok := o.GapSummary()
	if !ok {
		return nil
	}
	return &uiv1.OverheadSummary{
		Median:         durationpb.New(s.Median),
		Q1:             durationpb.New(s.Q1),
		Q3:             durationpb.New(s.Q3),
		MedianLow:      durationpb.New(s.MedianLow),
		MedianHigh:     durationpb.New(s.MedianHigh),
		HasMedianRange: s.HasMedianRange,
	}
}
