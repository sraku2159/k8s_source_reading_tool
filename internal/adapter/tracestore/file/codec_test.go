package file

import (
	"reflect"
	"testing"
	"time"

	"github.com/sraku2159/k8s_source_reading_tool/internal/core/domain"
)

// バージョン 2 と 3 の domain.Step の JSON で Lost が 0 より大きい行は、捨てた数の通知として読む。
func TestLegacyStepReadsLost(t *testing.T) {
	at := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	got, err := legacyStep([]byte(`{"ID":"s3","Component":"etcd","Time":"2026-12-06T10:00:00Z","Lost":4}`))
	want := storedStep{lost: &domain.TraceLoss{ID: "s3", Lost: domain.LostEvents{Component: "etcd", Time: at, Count: 4}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("legacyStep(lost) = %+v, %v, want %+v", got, err, want)
	}
	got, err = legacyStep([]byte(`{"ID":"s1","Component":"etcd","Function":"f","Lost":0}`))
	if err != nil || got.lost != nil || got.step.ID != "s1" || got.step.Function != "f" {
		t.Errorf("legacyStep(step) = %+v, %v, want the step s1", got, err)
	}
}

// 捨てた数のステップは、記録した順のまま捨てた数の通知に移り、関連付けられなかった処理から外れる。元のトレースは
// 書き換えない。
func TestWithStoredStepsMovesLosses(t *testing.T) {
	loss := func(id domain.StepID) *domain.TraceLoss {
		return &domain.TraceLoss{ID: id, Lost: domain.LostEvents{Component: "etcd", Count: 2}}
	}
	result := &domain.TraceResult{Uncorrelated: []domain.StepID{"s1", "l1", "l2"}}
	in := domain.Trace{ID: "t", Result: result}
	got := withStoredSteps(in, []storedStep{{step: domain.Step{ID: "s1"}}, {lost: loss("l1")}, {step: domain.Step{ID: "s2"}}, {lost: loss("l2")}})
	want := domain.Trace{
		ID:     "t",
		Steps:  []domain.Step{{ID: "s1"}, {ID: "s2"}},
		Losses: []domain.TraceLoss{*loss("l1"), *loss("l2")},
		Result: &domain.TraceResult{Uncorrelated: []domain.StepID{"s1"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("withStoredSteps = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(result.Uncorrelated, []domain.StepID{"s1", "l1", "l2"}) {
		t.Errorf("withStoredSteps changed the original result: %v", result.Uncorrelated)
	}
}
