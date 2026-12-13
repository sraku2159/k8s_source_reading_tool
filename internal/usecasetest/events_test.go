package usecasetest_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	publisherfake "github.com/sraku2159/k8s_source_reading_tool/internal/adapter/eventpublisher/fake"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
	"github.com/sraku2159/k8s_source_reading_tool/internal/core/usecase"
)

// PublishStep は、記録の途中のトレースに足したステップを trace-step と current-position の順に配信する。
// 捨てたイベントのステップは位置を持たないので、trace-step だけを配信する。
func TestPublishStep(t *testing.T) {
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	observed := domain.Step{ID: "s1", Probe: "txn", Component: "etcd", Function: "Txn", Time: at,
		Stack: []domain.Frame{{Function: "Txn", File: "server.go", Line: 12}}}
	lost := domain.Step{ID: "s2", Component: "etcd", Time: at, Lost: 3}
	cases := []struct {
		name  string
		step  domain.Step
		kinds []domain.UIEventKind
		data  []any
	}{
		{
			name:  "observed step",
			step:  observed,
			kinds: []domain.UIEventKind{domain.UIEventTraceStep, domain.UIEventCurrentPosition},
			data: []any{
				usecase.NewTraceStepEvent("t1", observed),
				usecase.CurrentPositionEvent{TraceID: "t1", StepID: "s1", Component: "etcd",
					Frame: usecase.EventFrame{Function: "Txn", File: "server.go", Line: 12}, Time: at},
			},
		},
		{
			name:  "lost step",
			step:  lost,
			kinds: []domain.UIEventKind{domain.UIEventTraceStep},
			data:  []any{usecase.NewTraceStepEvent("t1", lost)},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			events := publisherfake.New()
			if err := usecase.PublishStep(t.Context(), events, "t1", c.step); err != nil {
				t.Fatal(err)
			}
			got := events.Events()
			if len(got) != len(c.kinds) {
				t.Fatalf("got %d events, want %d", len(got), len(c.kinds))
			}
			for i, e := range got {
				if e.Kind != c.kinds[i] {
					t.Errorf("event %d kind = %s, want %s", i, e.Kind, c.kinds[i])
				}
				want, err := json.Marshal(c.data[i])
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(e.Data, want) {
					t.Errorf("event %d data = %s, want %s", i, e.Data, want)
				}
			}
		})
	}
}

type failingPublisher struct{ err error }

func (f failingPublisher) Publish(context.Context, domain.UIEventKind, []byte) (domain.UIEventID, error) {
	return 0, f.err
}

func TestPublishStepReportsPublishErrors(t *testing.T) {
	boom := errors.New("boom")
	err := usecase.PublishStep(t.Context(), failingPublisher{boom}, "t1", domain.Step{ID: "s1"})
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}
